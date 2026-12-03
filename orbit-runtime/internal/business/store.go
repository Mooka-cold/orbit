package business

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("business task not found")

type Store struct{ pool *pgxpool.Pool }

func New(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("business tasks require PostgreSQL")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) tenantTx(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT set_config('orbit.tenant_id',$1,true)`, tenant); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Reconcile(ctx context.Context, tenant string) error {
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO teams(tenant_id,id,name,description) VALUES($1,'team_default','默认团队','Orbit 默认业务团队') ON CONFLICT DO NOTHING`, tenant); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO team_memberships(tenant_id,team_id,user_id,relationship)
			SELECT tenant_id,'team_default',id,CASE WHEN role IN ('platform_admin','tenant_admin') THEN 'leader' ELSE 'member' END FROM users WHERE tenant_id=$1 ON CONFLICT DO NOTHING`, tenant); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT r.id,w.id,w.name,w.objective,w.owner_agent_id,COALESCE(w.approval_user_id,''),r.state,r.cost_usd,r.created_at,r.updated_at,r.finished_at,w.deadline_minutes,w.budget_usd,
			COALESCE((SELECT name FROM step_runs s WHERE s.tenant_id=r.tenant_id AND s.run_id=r.id AND s.state IN ('running','pending') ORDER BY s.step_index LIMIT 1),'已完成')
			FROM work_runs r JOIN works w ON w.tenant_id=r.tenant_id AND w.id=r.work_id WHERE r.tenant_id=$1 ORDER BY r.created_at`, tenant)
		if err != nil {
			return err
		}
		type projection struct {
			runID, workID, title, objective, agentID, approvalUser, state string
			cost                                                          float64
			created, updated                                              time.Time
			finished                                                      *time.Time
			sla                                                           int
			budget                                                        float64
			stage                                                         string
		}
		items := []projection{}
		for rows.Next() {
			var p projection
			if err := rows.Scan(&p.runID, &p.workID, &p.title, &p.objective, &p.agentID, &p.approvalUser, &p.state, &p.cost, &p.created, &p.updated, &p.finished, &p.sla, &p.budget, &p.stage); err != nil {
				rows.Close()
				return err
			}
			items = append(items, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		var fallbackUser string
		_ = tx.QueryRow(ctx, `SELECT id FROM users WHERE tenant_id=$1 ORDER BY CASE role WHEN 'platform_admin' THEN 0 WHEN 'tenant_admin' THEN 1 ELSE 2 END,created_at LIMIT 1`, tenant).Scan(&fallbackUser)
		for _, p := range items {
			status, health, reason := taskState(p.state, p.created, p.updated, p.finished, p.sla)
			requester := p.approvalUser
			if requester == "" {
				requester = fallbackUser
			}
			id := stableTaskID(p.runID)
			deadline := p.created.Add(time.Duration(max(1, p.sla)) * time.Minute)
			_, err = tx.Exec(ctx, `INSERT INTO business_tasks(tenant_id,id,team_id,title,objective,requester_user_id,owner_agent_id,work_id,current_run_id,status,health,current_stage,attention_reason,deadline_at,sla_minutes,budget_usd,cost_usd,created_at,updated_at,finished_at)
				VALUES($1,$2,'team_default',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
				ON CONFLICT(tenant_id,current_run_id) DO UPDATE SET title=EXCLUDED.title,objective=EXCLUDED.objective,owner_agent_id=EXCLUDED.owner_agent_id,status=EXCLUDED.status,health=EXCLUDED.health,current_stage=EXCLUDED.current_stage,attention_reason=EXCLUDED.attention_reason,deadline_at=EXCLUDED.deadline_at,cost_usd=EXCLUDED.cost_usd,updated_at=EXCLUDED.updated_at,finished_at=EXCLUDED.finished_at`,
				tenant, id, p.title, p.objective, requester, p.agentID, p.workID, p.runID, status, health, p.stage, reason, deadline, p.sla, p.budget, p.cost, p.created, p.updated, p.finished)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE work_runs SET business_task_id=$3 WHERE tenant_id=$1 AND id=$2`, tenant, p.runID, id); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO task_status_events(tenant_id,id,task_id,event_type,to_status,actor_type,actor_id,summary,created_at)
				VALUES($1,$2,$3,'work_started','running','agent',$4,'Agent 已开始执行任务',$5) ON CONFLICT DO NOTHING`, tenant, stableEventID(p.runID, "started"), id, p.agentID, p.created); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO task_status_events(tenant_id,id,task_id,event_type,to_status,actor_type,actor_id,summary,created_at)
				VALUES($1,$2,$3,'work_state',$4,'agent',$5,$6,$7) ON CONFLICT DO NOTHING`, tenant, stableEventID(p.runID, p.state), id, status, p.agentID, projectionSummary(p.state), p.updated); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO user_inbox_items(tenant_id,id,task_id,assignee_user_id,assignee_role,item_type,title,detail,impact,action_label,state,priority,due_at,source_type,source_id,created_at)
			SELECT a.tenant_id,'inbox_'||substr(md5(a.id||':approval'),1,16),b.id,COALESCE(NULLIF(a.requested_from,''),b.requester_user_id),'','approval','请确认任务结果',a.reason,'批准后任务将继续交付','查看并审批','open','high',b.deadline_at,'approval',a.id,a.created_at
			FROM approvals a JOIN business_tasks b ON b.tenant_id=a.tenant_id AND b.current_run_id=a.run_id WHERE a.tenant_id=$1 AND a.state='pending'
			ON CONFLICT(tenant_id,source_type,source_id,item_type) DO UPDATE SET state='open',detail=EXCLUDED.detail,due_at=EXCLUDED.due_at,completed_at=NULL`, tenant); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE user_inbox_items i SET state='completed',completed_at=COALESCE(i.completed_at,now()) FROM approvals a WHERE i.tenant_id=$1 AND i.tenant_id=a.tenant_id AND i.source_type='approval' AND i.source_id=a.id AND a.state<>'pending'`, tenant); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO user_inbox_items(tenant_id,id,task_id,assignee_user_id,item_type,title,detail,impact,action_label,state,priority,due_at,source_type,source_id,created_at)
			SELECT tenant_id,'inbox_'||substr(md5(id||':failure'),1,16),id,requester_user_id,'failure','任务执行失败',attention_reason,'任务尚未产生有效交付','查看失败原因','open','high',deadline_at,'business_task',id,updated_at
			FROM business_tasks WHERE tenant_id=$1 AND status='failed'
			ON CONFLICT(tenant_id,source_type,source_id,item_type) DO UPDATE SET detail=EXCLUDED.detail,state='open',completed_at=NULL`, tenant)
		return err
	})
}

func taskState(runState string, created, updated time.Time, finished *time.Time, sla int) (string, string, string) {
	switch runState {
	case "queued", "planning":
		return "queued", "normal", "Agent 已接收任务，等待开始"
	case "running":
		if time.Now().UTC().After(created.Add(time.Duration(max(1, sla)) * time.Minute)) {
			return "at_risk", "high_risk", "任务已超过承诺完成时间"
		}
		if time.Since(updated) > 10*time.Minute {
			return "at_risk", "attention", "任务已超过 10 分钟没有新进展"
		}
		return "running", "normal", ""
	case "awaiting_approval":
		return "waiting_me", "attention", "交付前需要人工确认"
	case "completed":
		if finished != nil && finished.After(created.Add(time.Duration(max(1, sla))*time.Minute)) {
			return "completed", "attention", "任务已完成，但超过承诺时间"
		}
		return "completed", "normal", ""
	case "failed":
		return "failed", "high_risk", "Agent 执行失败，需要决定重试或接管"
	case "cancelled":
		return "cancelled", "normal", ""
	default:
		return "configuring", "normal", ""
	}
}

func (s *Store) Create(ctx context.Context, tenant, user string, req CreateTaskRequest) (*Task, error) {
	req.Title = strings.TrimSpace(req.Title)
	req.Objective = strings.TrimSpace(req.Objective)
	if req.Title == "" {
		return nil, errors.New("任务名称不能为空")
	}
	if req.Objective == "" {
		req.Objective = req.Title
	}
	if req.TeamID == "" {
		req.TeamID = "team_default"
	}
	if req.Priority != "low" && req.Priority != "high" && req.Priority != "urgent" {
		req.Priority = "normal"
	}
	if req.SLAMinutes <= 0 {
		req.SLAMinutes = 30
	}
	if len(req.CompletionCriteria) == 0 {
		req.CompletionCriteria = json.RawMessage(`[]`)
	}
	now := time.Now().UTC()
	id := newID("bt")
	deadline := req.DeadlineAt
	if deadline == nil {
		v := now.Add(time.Duration(req.SLAMinutes) * time.Minute)
		deadline = &v
	}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO teams(tenant_id,id,name,description) VALUES($1,'team_default','默认团队','Orbit 默认业务团队') ON CONFLICT DO NOTHING`, tenant); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO team_memberships(tenant_id,team_id,user_id,relationship) VALUES($1,$2,$3,'member') ON CONFLICT DO NOTHING`, tenant, req.TeamID, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_tasks(tenant_id,id,team_id,title,objective,requester_user_id,status,health,priority,current_stage,attention_reason,deadline_at,sla_minutes,completion_criteria,input_status,output_status,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,'configuring','normal',$7,'明确任务所需信息','还需要确认输入、交付物和执行方式',$8,$9,$10,'{}','{}',$11,$11)`, tenant, id, req.TeamID, req.Title, req.Objective, user, req.Priority, deadline, req.SLAMinutes, req.CompletionCriteria, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO task_status_events(tenant_id,id,task_id,event_type,to_status,actor_type,actor_id,summary,created_at) VALUES($1,$2,$3,'created','configuring','user',$4,'任务已创建，等待补充配置',$5)`, tenant, newID("event"), id, user, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO user_inbox_items(tenant_id,id,task_id,assignee_user_id,item_type,title,detail,impact,action_label,state,priority,due_at,source_type,source_id,created_at) VALUES($1,$2,$3,$4,'configuration','继续配置任务','确认输入、交付物、执行时间和审批方式','完成配置后 Agent 才能安全开始','继续配置','open',$5,$6,'business_task',$3,$7)`, tenant, newID("inbox"), id, user, req.Priority, deadline, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Task(ctx, tenant, user, true, id)
}

func (s *Store) Configure(ctx context.Context, tenant, user string, admin bool, id string, req ConfigureTaskRequest) (*Task, error) {
	if len(req.Input) == 0 || !json.Valid(req.Input) {
		return nil, errors.New("请先配置任务输入")
	}
	if len(req.Output) == 0 || !json.Valid(req.Output) {
		return nil, errors.New("请先配置任务输出")
	}
	if len(req.CompletionCriteria) == 0 {
		req.CompletionCriteria = json.RawMessage(`[]`)
	}
	if !json.Valid(req.CompletionCriteria) {
		return nil, errors.New("完成标准格式无效")
	}
	if _, err := s.Task(ctx, tenant, user, admin, id); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	status, health := "configuring", "normal"
	stage, reason, eventSummary := "配置任务输入与输出", "配置草稿已保存，可以随时继续", "任务配置草稿已保存"
	if req.Confirm {
		if len(req.MissingPlugins) > 0 {
			health = "attention"
			stage = "等待安装所需 Plugin"
			reason = "缺少 Plugin：" + strings.Join(req.MissingPlugins, "、")
			eventSummary = "配置已确认，但缺少执行所需的 Plugin"
		} else {
			status = "waiting_confirmation"
			stage = "配置已完成"
			reason = "执行方案已具备生成条件"
			eventSummary = "任务输入、输出和治理配置已确认"
		}
	}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE business_tasks SET input_status=$5,output_status=$6,completion_criteria=$7,status=$8,health=$9,current_stage=$10,attention_reason=$11,updated_at=$12 WHERE tenant_id=$1 AND id=$2 AND ($4 OR requester_user_id=$3 OR owner_user_id=$3)`, tenant, id, user, admin, req.Input, req.Output, req.CompletionCriteria, status, health, stage, reason, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err = tx.Exec(ctx, `INSERT INTO task_status_events(tenant_id,id,task_id,event_type,to_status,actor_type,actor_id,summary,metadata,created_at) VALUES($1,$2,$3,'configuration',$4,'user',$5,$6,$7,$8)`, tenant, newID("event"), id, status, user, eventSummary, json.RawMessage(`{"source":"guided_configuration"}`), now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE user_inbox_items SET title=$4,detail=$5,impact=$6,action_label=$7,state=$8,completed_at=CASE WHEN $8='completed' THEN $9::timestamptz ELSE NULL END WHERE tenant_id=$1 AND task_id=$2 AND assignee_user_id=$3 AND item_type='configuration'`, tenant, id, user,
			map[bool]string{true: "任务配置需要处理", false: "继续配置任务"}[req.Confirm], reason, map[bool]string{true: "补齐能力后 Agent 才能执行", false: "完成配置后 Agent 才能安全开始"}[len(req.MissingPlugins) > 0], map[bool]string{true: "查看能力缺口", false: "继续配置"}[len(req.MissingPlugins) > 0], map[bool]string{true: "completed", false: "open"}[req.Confirm && len(req.MissingPlugins) == 0], now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Task(ctx, tenant, user, admin, id)
}

func (s *Store) RequestPlugin(ctx context.Context, tenant, user string, admin bool, taskID, pluginName, reason string, requirements json.RawMessage) (*PluginInstallRequest, error) {
	pluginName = strings.TrimSpace(pluginName)
	if pluginName == "" {
		return nil, errors.New("Plugin 名称不能为空")
	}
	if len(requirements) == 0 {
		requirements = json.RawMessage(`{}`)
	}
	if !json.Valid(requirements) {
		return nil, errors.New("接入要求格式无效")
	}
	if _, err := s.Task(ctx, tenant, user, admin, taskID); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	requestID := newID("plugin_request")
	var out PluginInstallRequest
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `INSERT INTO plugin_install_requests(tenant_id,id,task_id,requested_by,plugin_name,status,reason,requirements,created_at,updated_at)
			VALUES($1,$2,$3,$4,$5,'requested',$6,$7,$8,$8)
			ON CONFLICT(tenant_id,task_id,plugin_name) DO UPDATE SET reason=EXCLUDED.reason,requirements=EXCLUDED.requirements,updated_at=EXCLUDED.updated_at
			RETURNING id,task_id,plugin_name,status,reason,requirements,created_at,updated_at`, tenant, requestID, taskID, user, pluginName, strings.TrimSpace(reason), requirements, now)
		if err := row.Scan(&out.ID, &out.TaskID, &out.PluginName, &out.Status, &out.Reason, &out.Requirements, &out.CreatedAt, &out.UpdatedAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE business_tasks SET health='attention',current_stage='等待管理员接入 Plugin',attention_reason=$3,updated_at=$4 WHERE tenant_id=$1 AND id=$2`, tenant, taskID, "Plugin 接入申请已提交："+pluginName, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO task_status_events(tenant_id,id,task_id,event_type,to_status,actor_type,actor_id,summary,metadata,created_at) VALUES($1,$2,$3,'plugin_requested','configuring','user',$4,$5,$6,$7)`, tenant, newID("event"), taskID, user, "已提交 Plugin 接入申请："+pluginName, requirements, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO user_inbox_items(tenant_id,id,task_id,assignee_role,item_type,title,detail,impact,action_label,state,priority,source_type,source_id,created_at)
			VALUES($1,$2,$3,'tenant_admin','plugin_request','处理 Plugin 接入申请',$4,$5,'查看接入申请','open','high','plugin_request',$6,$7)
			ON CONFLICT(tenant_id,source_type,source_id,item_type) DO UPDATE SET state='open',detail=EXCLUDED.detail,completed_at=NULL`, tenant, newID("inbox"), taskID, pluginName+" · "+strings.TrimSpace(reason), "完成接入后任务才能继续", out.ID, now)
		return err
	})
	return &out, err
}

func (s *Store) List(ctx context.Context, tenant, user string, admin bool, status string, limit int) ([]Task, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	out := []Task{}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		args := []any{tenant, user, admin, limit}
		filter := ""
		if status != "" {
			args = append(args, status)
			filter = " AND b.status=$5"
		}
		rows, err := tx.Query(ctx, `SELECT b.id,b.tenant_id,b.team_id,t.name,b.title,b.objective,b.requester_user_id,b.owner_user_id,b.owner_agent_id,COALESCE(b.work_id,''),COALESCE(b.current_run_id,''),b.status,b.health,b.priority,b.current_stage,b.attention_reason,b.deadline_at,b.sla_minutes,b.completion_criteria,b.input_status,b.output_status,b.budget_usd,b.cost_usd,b.created_at,b.updated_at,b.finished_at FROM business_tasks b JOIN teams t ON t.tenant_id=b.tenant_id AND t.id=b.team_id WHERE b.tenant_id=$1 AND ($3 OR b.requester_user_id=$2 OR b.owner_user_id=$2 OR EXISTS(SELECT 1 FROM team_memberships m WHERE m.tenant_id=b.tenant_id AND m.team_id=b.team_id AND m.user_id=$2 AND m.relationship='leader'))`+filter+` ORDER BY CASE b.health WHEN 'high_risk' THEN 0 WHEN 'attention' THEN 1 ELSE 2 END,CASE b.status WHEN 'waiting_me' THEN 0 WHEN 'at_risk' THEN 1 ELSE 2 END,b.updated_at DESC LIMIT $4`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v Task
			if err := scanTask(rows, &v); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) Task(ctx context.Context, tenant, user string, admin bool, id string) (*Task, error) {
	var out Task
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `SELECT b.id,b.tenant_id,b.team_id,t.name,b.title,b.objective,b.requester_user_id,b.owner_user_id,b.owner_agent_id,COALESCE(b.work_id,''),COALESCE(b.current_run_id,''),b.status,b.health,b.priority,b.current_stage,b.attention_reason,b.deadline_at,b.sla_minutes,b.completion_criteria,b.input_status,b.output_status,b.budget_usd,b.cost_usd,b.created_at,b.updated_at,b.finished_at FROM business_tasks b JOIN teams t ON t.tenant_id=b.tenant_id AND t.id=b.team_id WHERE b.tenant_id=$1 AND b.id=$4 AND ($3 OR b.requester_user_id=$2 OR b.owner_user_id=$2 OR EXISTS(SELECT 1 FROM team_memberships m WHERE m.tenant_id=b.tenant_id AND m.team_id=b.team_id AND m.user_id=$2 AND m.relationship='leader'))`, tenant, user, admin, id)
		if err := scanTask(row, &out); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else {
			return err
		}
	})
	return &out, err
}

type scanner interface{ Scan(...any) error }

func scanTask(row scanner, v *Task) error {
	return row.Scan(&v.ID, &v.TenantID, &v.TeamID, &v.TeamName, &v.Title, &v.Objective, &v.RequesterUserID, &v.OwnerUserID, &v.OwnerAgentID, &v.WorkID, &v.CurrentRunID, &v.Status, &v.Health, &v.Priority, &v.CurrentStage, &v.AttentionReason, &v.DeadlineAt, &v.SLAMinutes, &v.CompletionCriteria, &v.InputStatus, &v.OutputStatus, &v.BudgetUSD, &v.CostUSD, &v.CreatedAt, &v.UpdatedAt, &v.FinishedAt)
}

func (s *Store) Detail(ctx context.Context, tenant, user string, admin bool, id string) (*Detail, error) {
	task, err := s.Task(ctx, tenant, user, admin, id)
	if err != nil {
		return nil, err
	}
	d := &Detail{Task: *task, Steps: []Step{}, Artifacts: []Artifact{}, Events: []Event{}}
	err = s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		if task.CurrentRunID != "" {
			rows, err := tx.Query(ctx, `SELECT id,name,kind,COALESCE(skill,''),state,error,started_at,finished_at FROM step_runs WHERE tenant_id=$1 AND run_id=$2 ORDER BY step_index`, tenant, task.CurrentRunID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var v Step
				if err := rows.Scan(&v.ID, &v.Name, &v.Kind, &v.Capability, &v.State, &v.Error, &v.StartedAt, &v.FinishedAt); err != nil {
					rows.Close()
					return err
				}
				d.Steps = append(d.Steps, v)
			}
			rows.Close()
			rows, err = tx.Query(ctx, `SELECT id,name,media_type,size,sha256,created_at FROM artifacts WHERE tenant_id=$1 AND run_id=$2 ORDER BY created_at`, tenant, task.CurrentRunID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var v Artifact
				if err := rows.Scan(&v.ID, &v.Name, &v.MediaType, &v.Size, &v.SHA256, &v.CreatedAt); err != nil {
					rows.Close()
					return err
				}
				d.Artifacts = append(d.Artifacts, v)
			}
			rows.Close()
			_ = tx.QueryRow(ctx, `SELECT id,state FROM approvals WHERE tenant_id=$1 AND run_id=$2 ORDER BY created_at DESC LIMIT 1`, tenant, task.CurrentRunID).Scan(&d.ApprovalID, &d.Approval)
			_ = tx.QueryRow(ctx, `SELECT error FROM work_runs WHERE tenant_id=$1 AND id=$2`, tenant, task.CurrentRunID).Scan(&d.Error)
		}
		rows, err := tx.Query(ctx, `SELECT id,event_type,COALESCE(from_status,''),COALESCE(to_status,''),actor_type,actor_id,summary,metadata,created_at FROM task_status_events WHERE tenant_id=$1 AND task_id=$2 ORDER BY created_at DESC LIMIT 100`, tenant, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v Event
			if err := rows.Scan(&v.ID, &v.Type, &v.From, &v.To, &v.ActorType, &v.ActorID, &v.Summary, &v.Metadata, &v.CreatedAt); err != nil {
				return err
			}
			d.Events = append(d.Events, v)
		}
		return rows.Err()
	})
	return d, err
}

func (s *Store) Inbox(ctx context.Context, tenant, user string, admin bool, state string, limit int) ([]InboxItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if state == "" {
		state = "open"
	}
	out := []InboxItem{}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id,i.task_id,b.title,i.item_type,i.title,i.detail,i.impact,i.action_label,i.state,i.priority,i.due_at,i.created_at,i.completed_at FROM user_inbox_items i JOIN business_tasks b ON b.tenant_id=i.tenant_id AND b.id=i.task_id WHERE i.tenant_id=$1 AND i.state=$4 AND ($3 OR i.assignee_user_id=$2 OR (i.assignee_user_id='' AND b.requester_user_id=$2)) ORDER BY CASE i.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 ELSE 2 END,i.due_at NULLS LAST,i.created_at LIMIT $5`, tenant, user, admin, state, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v InboxItem
			if err := rows.Scan(&v.ID, &v.TaskID, &v.TaskTitle, &v.Type, &v.Title, &v.Detail, &v.Impact, &v.ActionLabel, &v.State, &v.Priority, &v.DueAt, &v.CreatedAt, &v.CompletedAt); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) CompleteInbox(ctx context.Context, tenant, user string, admin bool, id string) error {
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE user_inbox_items SET state='completed',completed_at=now() WHERE tenant_id=$1 AND id=$2 AND ($4 OR assignee_user_id=$3)`, tenant, id, user, admin)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) Home(ctx context.Context, tenant, user, role string, admin bool) (*Home, error) {
	tasks, err := s.List(ctx, tenant, user, admin, "", 1000)
	if err != nil {
		return nil, err
	}
	items, err := s.Inbox(ctx, tenant, user, admin, "open", 5)
	if err != nil {
		return nil, err
	}
	h := &Home{RoleLabel: "我的工作", Attention: items, Recent: tasks, Metrics: HomeMetrics{}}
	if admin {
		h.RoleLabel = "团队负责人"
	}
	if len(h.Recent) > 6 {
		h.Recent = h.Recent[:6]
	}
	for _, t := range tasks {
		h.Metrics.Total++
		h.Metrics.CostUSD += t.CostUSD
		switch t.Status {
		case "completed":
			h.Metrics.Completed++
			h.Metrics.OnTimeDenominator++
			if t.Health == "normal" {
				h.Metrics.OnTimeNumerator++
			}
		case "running", "queued":
			h.Metrics.Running++
		case "waiting_me":
			h.Metrics.WaitingForMe++
		case "at_risk":
			h.Metrics.AtRisk++
		case "failed":
			h.Metrics.Failed++
		}
		if t.Health == "high_risk" && t.Status != "failed" {
			h.Metrics.AtRisk++
		}
	}
	return h, nil
}

func stableTaskID(run string) string {
	sum := sha256.Sum256([]byte(run))
	return "bt_" + hex.EncodeToString(sum[:8])
}
func stableEventID(run, state string) string {
	sum := sha256.Sum256([]byte(run + ":" + state))
	return "event_" + hex.EncodeToString(sum[:8])
}
func projectionSummary(state string) string {
	switch state {
	case "completed":
		return "Agent 已完成任务并生成交付结果"
	case "awaiting_approval":
		return "Agent 已提交结果，等待人工审批"
	case "failed":
		return "Agent 执行失败，等待人工介入"
	case "cancelled":
		return "任务已取消"
	case "queued", "planning":
		return "任务已进入 Agent 执行队列"
	default:
		return "Agent 正在执行任务"
	}
}
func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
