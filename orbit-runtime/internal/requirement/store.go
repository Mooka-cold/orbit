package requirement

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("requirement not found")

type Store struct{ pool *pgxpool.Pool }

func New(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("requirements require PostgreSQL")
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

func (s *Store) Create(ctx context.Context, tenant, initiatorID, initiatorName, initiatorType string, req CreateRequest) (*Detail, error) {
	req.Title = strings.TrimSpace(req.Title)
	req.Objective = strings.TrimSpace(req.Objective)
	if req.Title == "" {
		return nil, errors.New("需求名称不能为空")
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
	if initiatorType != "agent" && initiatorType != "system" {
		initiatorType = "human"
	}
	now := time.Now().UTC()
	requirementID, threadID := newID("req"), newID("thread")
	brief := json.RawMessage(`{"problem":"","users":[],"scope":[],"acceptance":[],"constraints":[]}`)
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO requirements(tenant_id,id,team_id,title,objective,brief,initiator_type,initiator_id,status,health,priority,current_stage,deadline_at,budget_usd,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'clarifying','normal',$9,'需求澄清',$10,$11,$12,$12)`, tenant, requirementID, req.TeamID, req.Title, req.Objective, brief, initiatorType, initiatorID, req.Priority, req.DeadlineAt, req.BudgetUSD, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_threads(tenant_id,id,requirement_id,title,status,created_at,updated_at) VALUES($1,$2,$3,$4,'active',$5,$5)`, tenant, threadID, requirementID, req.Title, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_participants(tenant_id,thread_id,participant_type,participant_id,display_name,role,state,joined_at) VALUES($1,$2,$3,$4,$5,'initiator','active',$6)`, tenant, threadID, initiatorType, initiatorID, initiatorName, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'requirement.created',$4,$5,$6,$7,$8,$9,'{}',$10)`, tenant, newID("msg"), threadID, initiatorType, initiatorID, initiatorName, req.Objective, requirementID, "requirement-created", now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'requirement.clarification','system','orbit_requirement_agent','需求 Agent','我会先帮你澄清目标和验收标准，然后邀请合适的研发 Agent 加入。先说说：谁会使用这个能力，成功后最重要的结果是什么？',$4,'initial-clarification','{}',$5)`, tenant, newID("msg"), threadID, requirementID, now.Add(time.Millisecond))
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Detail(ctx, tenant, requirementID)
}

func (s *Store) List(ctx context.Context, tenant string, limit int) ([]Requirement, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	out := []Requirement{}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,tenant_id,team_id,title,objective,brief,initiator_type,initiator_id,status,health,priority,current_stage,attention_reason,runtime_session_id,deadline_at,budget_usd,cost_usd,created_at,updated_at,completed_at FROM requirements WHERE tenant_id=$1 ORDER BY CASE health WHEN 'high_risk' THEN 0 WHEN 'attention' THEN 1 ELSE 2 END,updated_at DESC LIMIT $2`, tenant, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v Requirement
			if err := scanRequirement(rows, &v); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) Detail(ctx context.Context, tenant, id string) (*Detail, error) {
	out := Detail{Thread: Thread{Participants: []Participant{}, Messages: []Message{}}, Tasks: []Task{}}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		if err := scanRequirement(tx.QueryRow(ctx, `SELECT id,tenant_id,team_id,title,objective,brief,initiator_type,initiator_id,status,health,priority,current_stage,attention_reason,runtime_session_id,deadline_at,budget_usd,cost_usd,created_at,updated_at,completed_at FROM requirements WHERE tenant_id=$1 AND id=$2`, tenant, id), &out.Requirement); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := scanThread(tx.QueryRow(ctx, `SELECT id,requirement_id,title,status,summary,context_version,created_at,updated_at FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, id), &out.Thread); err != nil {
			return err
		}
		participants, err := tx.Query(ctx, `SELECT participant_type,participant_id,display_name,role,state,joined_at FROM requirement_participants WHERE tenant_id=$1 AND thread_id=$2 ORDER BY joined_at`, tenant, out.Thread.ID)
		if err != nil {
			return err
		}
		for participants.Next() {
			var v Participant
			if err := participants.Scan(&v.Type, &v.ID, &v.DisplayName, &v.Role, &v.State, &v.JoinedAt); err != nil {
				participants.Close()
				return err
			}
			out.Thread.Participants = append(out.Thread.Participants, v)
		}
		participants.Close()
		messages, err := tx.Query(ctx, `SELECT id,thread_id,message_type,sender_type,sender_id,sender_name,content,COALESCE(reply_to_id,''),correlation_id,idempotency_key,payload,created_at FROM requirement_messages WHERE tenant_id=$1 AND thread_id=$2 ORDER BY created_at,id`, tenant, out.Thread.ID)
		if err != nil {
			return err
		}
		for messages.Next() {
			var v Message
			if err := messages.Scan(&v.ID, &v.ThreadID, &v.Type, &v.SenderType, &v.SenderID, &v.SenderName, &v.Content, &v.ReplyToID, &v.CorrelationID, &v.IdempotencyKey, &v.Payload, &v.CreatedAt); err != nil {
				messages.Close()
				return err
			}
			out.Thread.Messages = append(out.Thread.Messages, v)
		}
		messages.Close()
		tasks, err := tx.Query(ctx, `SELECT id,requirement_id,COALESCE(parent_task_id,''),title,description,task_type,state,assignee_type,assignee_id,dependency_ids,created_at,updated_at,completed_at FROM requirement_tasks WHERE tenant_id=$1 AND requirement_id=$2 ORDER BY created_at,id`, tenant, id)
		if err != nil {
			return err
		}
		for tasks.Next() {
			var v Task
			if err := tasks.Scan(&v.ID, &v.RequirementID, &v.ParentTaskID, &v.Title, &v.Description, &v.Type, &v.State, &v.AssigneeType, &v.AssigneeID, &v.DependencyIDs, &v.CreatedAt, &v.UpdatedAt, &v.CompletedAt); err != nil {
				return err
			}
			out.Tasks = append(out.Tasks, v)
		}
		if err := tasks.Err(); err != nil {
			tasks.Close()
			return err
		}
		tasks.Close()
		var execution Execution
		err = tx.QueryRow(ctx, `SELECT id,work_id,state,error,updated_at FROM work_runs WHERE tenant_id=$1 AND requirement_id=$2 ORDER BY created_at DESC LIMIT 1`, tenant, id).Scan(&execution.RunID, &execution.WorkID, &execution.State, &execution.Error, &execution.UpdatedAt)
		if err == nil {
			out.Execution = &execution
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var turn AgentTurn
		err = tx.QueryRow(ctx, `SELECT id,tenant_id,requirement_id,thread_id,user_message_id,session_id,state,fencing_token,attempt,error,created_at,updated_at,finished_at FROM requirement_agent_turns WHERE tenant_id=$1 AND requirement_id=$2 ORDER BY created_at DESC LIMIT 1`, tenant, id).Scan(&turn.ID, &turn.TenantID, &turn.RequirementID, &turn.ThreadID, &turn.UserMessageID, &turn.SessionID, &turn.State, &turn.FencingToken, &turn.Attempt, &turn.Error, &turn.CreatedAt, &turn.UpdatedAt, &turn.FinishedAt)
		if err == nil {
			out.AgentTurn = &turn
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return nil
	})
	return &out, err
}

func (s *Store) EnqueueAgentTurn(ctx context.Context, tenant, requirementID, threadID, userMessageID string) (*AgentTurn, error) {
	turn := &AgentTurn{ID: newID("turn"), TenantID: tenant, RequirementID: requirementID, ThreadID: threadID, UserMessageID: userMessageID, State: "queued", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO requirement_agent_turns(tenant_id,id,requirement_id,thread_id,user_message_id,state,created_at,updated_at) VALUES($1,$2,$3,$4,$5,'queued',$6,$6) ON CONFLICT(tenant_id,user_message_id) DO UPDATE SET updated_at=requirement_agent_turns.updated_at RETURNING id,state,created_at,updated_at`, tenant, turn.ID, requirementID, threadID, userMessageID, turn.CreatedAt).Scan(&turn.ID, &turn.State, &turn.CreatedAt, &turn.UpdatedAt)
	})
	return turn, err
}

func (s *Store) RetryAgentTurn(ctx context.Context, tenant, requirementID string) (*AgentTurn, error) {
	var turn AgentTurn
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `UPDATE requirement_agent_turns SET state='queued',available_at=now(),lease_owner=NULL,lease_until=NULL,error='',updated_at=now(),finished_at=NULL WHERE tenant_id=$1 AND id=(SELECT id FROM requirement_agent_turns WHERE tenant_id=$1 AND requirement_id=$2 AND state='failed' ORDER BY created_at DESC LIMIT 1) RETURNING id,tenant_id,requirement_id,thread_id,user_message_id,session_id,state,fencing_token,attempt,error,created_at,updated_at,finished_at`, tenant, requirementID).Scan(&turn.ID, &turn.TenantID, &turn.RequirementID, &turn.ThreadID, &turn.UserMessageID, &turn.SessionID, &turn.State, &turn.FencingToken, &turn.Attempt, &turn.Error, &turn.CreatedAt, &turn.UpdatedAt, &turn.FinishedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &turn, err
}

func (s *Store) ClaimAgentTurn(ctx context.Context, workerID string, lease time.Duration) (*AgentTurn, error) {
	rows, err := s.pool.Query(ctx, `SELECT tenant_id FROM tenants ORDER BY tenant_id`)
	if err != nil {
		return nil, err
	}
	var tenants []string
	for rows.Next() {
		var tenant string
		if err := rows.Scan(&tenant); err != nil {
			rows.Close()
			return nil, err
		}
		tenants = append(tenants, tenant)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, tenant := range tenants {
		var turn AgentTurn
		err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
			var id string
			err := tx.QueryRow(ctx, `SELECT id FROM requirement_agent_turns WHERE tenant_id=$1 AND ((state='queued' AND available_at<=now()) OR (state='running' AND lease_until<now())) ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1`, tenant).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			return tx.QueryRow(ctx, `UPDATE requirement_agent_turns SET state='running',lease_owner=$3,lease_until=now()+($4 * interval '1 second'),fencing_token=fencing_token+1,attempt=attempt+1,error='',updated_at=now() WHERE tenant_id=$1 AND id=$2 RETURNING id,tenant_id,requirement_id,thread_id,user_message_id,session_id,state,fencing_token,attempt,error,created_at,updated_at,finished_at`, tenant, id, workerID, lease.Seconds()).Scan(&turn.ID, &turn.TenantID, &turn.RequirementID, &turn.ThreadID, &turn.UserMessageID, &turn.SessionID, &turn.State, &turn.FencingToken, &turn.Attempt, &turn.Error, &turn.CreatedAt, &turn.UpdatedAt, &turn.FinishedAt)
		})
		if err != nil {
			return nil, err
		}
		if turn.ID != "" {
			return &turn, nil
		}
	}
	return nil, nil
}

func (s *Store) AgentTurnInput(ctx context.Context, turn *AgentTurn) (*Detail, string, error) {
	detail, err := s.Detail(ctx, turn.TenantID, turn.RequirementID)
	if err != nil {
		return nil, "", err
	}
	for _, message := range detail.Thread.Messages {
		if message.ID == turn.UserMessageID {
			return detail, message.Content, nil
		}
	}
	return nil, "", errors.New("触发消息不存在")
}

func (s *Store) BindAgentTurnSession(ctx context.Context, turn *AgentTurn, sessionID string) error {
	return s.tenantTx(ctx, turn.TenantID, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `UPDATE requirement_agent_turns SET session_id=$4,updated_at=now() WHERE tenant_id=$1 AND id=$2 AND fencing_token=$3 AND state='running'`, turn.TenantID, turn.ID, turn.FencingToken, sessionID)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return errors.New("agent turn lease lost")
		}
		return nil
	})
}

func (s *Store) CompleteAgentTurn(ctx context.Context, turn *AgentTurn, response string) error {
	return s.tenantTx(ctx, turn.TenantID, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		result, err := tx.Exec(ctx, `UPDATE requirement_agent_turns SET state='completed',lease_owner=NULL,lease_until=NULL,error='',updated_at=$4,finished_at=$4 WHERE tenant_id=$1 AND id=$2 AND fencing_token=$3 AND state='running'`, turn.TenantID, turn.ID, turn.FencingToken, now)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return errors.New("agent turn lease lost")
		}
		_, err = tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'requirement.clarification','agent','orbit_requirement_agent','需求 Agent',$4,$5,$6,'{}',$7) ON CONFLICT DO NOTHING`, turn.TenantID, newID("msg"), turn.ThreadID, response, turn.RequirementID, "agent-turn:"+turn.ID, now)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE requirement_threads SET updated_at=$3,context_version=context_version+1 WHERE tenant_id=$1 AND id=$2`, turn.TenantID, turn.ThreadID, now)
		}
		return err
	})
}

func (s *Store) FailAgentTurn(ctx context.Context, turn *AgentTurn, cause error) error {
	message := "需求 Agent 暂时未能完成回复，请重试。"
	errorText := cause.Error()
	if len(errorText) > 1000 {
		errorText = errorText[:1000]
	}
	return s.tenantTx(ctx, turn.TenantID, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		result, err := tx.Exec(ctx, `UPDATE requirement_agent_turns SET state='failed',lease_owner=NULL,lease_until=NULL,error=$4,updated_at=$5,finished_at=$5 WHERE tenant_id=$1 AND id=$2 AND fencing_token=$3 AND state='running'`, turn.TenantID, turn.ID, turn.FencingToken, errorText, now)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return errors.New("agent turn lease lost")
		}
		payload, _ := json.Marshal(map[string]string{"turn_id": turn.ID, "error": errorText})
		_, err = tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'blocker.reported','system','orbit','Orbit',$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, turn.TenantID, newID("msg"), turn.ThreadID, message, turn.RequirementID, "agent-turn-failed:"+turn.ID, payload, now)
		return err
	})
}

func (s *Store) AppendMessage(ctx context.Context, tenant, threadID string, m Message) (*Message, error) {
	m.Content = strings.TrimSpace(m.Content)
	if m.Content == "" {
		return nil, errors.New("消息内容不能为空")
	}
	if m.Type == "" {
		m.Type = "discussion.message"
	}
	if len(m.Payload) == 0 {
		m.Payload = json.RawMessage(`{}`)
	}
	if !json.Valid(m.Payload) {
		return nil, errors.New("消息 payload 无效")
	}
	m.ID = newID("msg")
	m.ThreadID = threadID
	m.CreatedAt = time.Now().UTC()
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,reply_to_id,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$10,$11,$12,$13) ON CONFLICT(tenant_id,thread_id,idempotency_key) WHERE idempotency_key<>'' DO UPDATE SET id=requirement_messages.id RETURNING id,created_at`, tenant, m.ID, threadID, m.Type, m.SenderType, m.SenderID, m.SenderName, m.Content, m.ReplyToID, m.CorrelationID, m.IdempotencyKey, m.Payload, m.CreatedAt)
		if err := row.Scan(&m.ID, &m.CreatedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE requirement_threads SET updated_at=$3,context_version=context_version+1 WHERE tenant_id=$1 AND id=$2`, tenant, threadID, m.CreatedAt)
		return err
	})
	return &m, err
}

func (s *Store) InviteAgent(ctx context.Context, tenant, requirementID, agentID, agentName, role string) error {
	if role == "" {
		role = "member"
	}
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		var threadID string
		if err := tx.QueryRow(ctx, `SELECT id FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, requirementID).Scan(&threadID); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		now := time.Now().UTC()
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_participants(tenant_id,thread_id,participant_type,participant_id,display_name,role,state,joined_at) VALUES($1,$2,'agent',$3,$4,$5,'active',$6) ON CONFLICT(tenant_id,thread_id,participant_type,participant_id) DO UPDATE SET display_name=EXCLUDED.display_name,role=EXCLUDED.role,state='active'`, tenant, threadID, agentID, agentName, role, now); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]string{"agent_id": agentID, "role": role})
		_, err := tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'team.joined','system','orbit','Orbit',$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, tenant, newID("msg"), threadID, agentName+" 已加入需求群，负责「"+role+"」。", requirementID, "agent-joined:"+agentID, payload, now)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE requirement_threads SET updated_at=$3,context_version=context_version+1 WHERE tenant_id=$1 AND id=$2`, tenant, threadID, now)
		}
		return err
	})
}

func (s *Store) PlanAgentTask(ctx context.Context, tenant, requirementID, agentID, agentName, role, title, description string) error {
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		taskID := newID("rtask")
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_tasks(tenant_id,id,requirement_id,title,description,task_type,state,assignee_type,assignee_id,dependency_ids,created_at,updated_at) VALUES($1,$2,$3,$4,$5,'work','offered','agent',$6,'[]',$7,$7) ON CONFLICT(tenant_id,requirement_id,title) DO UPDATE SET description=EXCLUDED.description,assignee_type='agent',assignee_id=EXCLUDED.assignee_id,updated_at=EXCLUDED.updated_at`, tenant, taskID, requirementID, title, description, agentID, now); err != nil {
			return err
		}
		var threadID string
		if err := tx.QueryRow(ctx, `SELECT id FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, requirementID).Scan(&threadID); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]string{"agent_id": agentID, "agent_name": agentName, "role": role, "task_title": title})
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'task.offered','system','orbit','Orbit',$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, tenant, newID("msg"), threadID, "已向 "+agentName+" 发出任务："+title, requirementID, "task-offered:"+title, payload, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE requirements SET status='planned',current_stage='团队已组建，等待 Agent 接受任务',updated_at=$3 WHERE tenant_id=$1 AND id=$2`, tenant, requirementID, now)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE requirement_threads SET updated_at=$3,context_version=context_version+1 WHERE tenant_id=$1 AND id=$2`, tenant, threadID, now)
		}
		return err
	})
}

func (s *Store) AttachRun(ctx context.Context, tenant, requirementID, runID string) error {
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		tag, err := tx.Exec(ctx, `UPDATE work_runs SET requirement_id=$3 WHERE tenant_id=$1 AND id=$2`, tenant, runID, requirementID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("work run not found")
		}
		if _, err = tx.Exec(ctx, `UPDATE requirements SET status='executing',current_stage='开发 Agent 正在实现与测试',updated_at=$3 WHERE tenant_id=$1 AND id=$2`, tenant, requirementID, now); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE requirement_tasks SET state='in_progress',updated_at=$3 WHERE tenant_id=$1 AND requirement_id=$2 AND assignee_type='agent' AND title='实现需求并提交代码'`, tenant, requirementID, now); err != nil {
			return err
		}
		var threadID string
		if err = tx.QueryRow(ctx, `SELECT id FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, requirementID).Scan(&threadID); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]string{"run_id": runID})
		_, err = tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'progress.updated','system','orbit','Orbit','开发 Agent 已开始在隔离 Workspace 中实现并测试需求。',$4,$5,$6,$7) ON CONFLICT DO NOTHING`, tenant, newID("msg"), threadID, requirementID, "run-started:"+runID, payload, now)
		return err
	})
}

func (s *Store) SyncExecution(ctx context.Context, tenant, requirementID string) error {
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		var runID, state, runError string
		var updated time.Time
		err := tx.QueryRow(ctx, `SELECT id,state,error,updated_at FROM work_runs WHERE tenant_id=$1 AND requirement_id=$2 ORDER BY created_at DESC LIMIT 1`, tenant, requirementID).Scan(&runID, &state, &runError, &updated)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		reqStatus, stage, messageType, message := "executing", "开发 Agent 正在实现与测试", "progress.updated", "开发 Agent 正在推进代码与测试。"
		switch state {
		case "awaiting_approval":
			reqStatus, stage, messageType, message = "reviewing", "代码与测试等待人工审查", "approval.requested", "代码变更与测试证据已经提交，请在批准后继续。"
		case "completed":
			reqStatus, stage, messageType, message = "releasing", "开发验收已通过，等待合并与发布", "decision.recorded", "本轮开发、测试与审查已验收；代码仍在隔离分支，尚未合并或上线。"
		case "cancelled":
			reqStatus, stage, messageType, message = "reviewing", "本轮开发已停止，证据保留", "decision.recorded", "本轮开发未被接受或已停止。讨论和执行证据均已保留，可确认范围后重新开发。"
		case "failed":
			reqStatus, stage, messageType, message = "executing", "开发执行失败，需要团队介入", "blocker.reported", "开发执行失败："+runError
			_, _ = tx.Exec(ctx, `UPDATE requirement_tasks SET state='blocked',updated_at=$3 WHERE tenant_id=$1 AND requirement_id=$2 AND state='in_progress'`, tenant, requirementID, updated)
		}
		if _, err = tx.Exec(ctx, `UPDATE requirements SET status=$3,current_stage=$4,health=CASE WHEN $5='failed' THEN 'high_risk' ELSE 'normal' END,attention_reason=CASE WHEN $5='failed' THEN $6 ELSE '' END,updated_at=GREATEST(updated_at,$7) WHERE tenant_id=$1 AND id=$2`, tenant, requirementID, reqStatus, stage, state, runError, updated); err != nil {
			return err
		}
		var threadID string
		if err = tx.QueryRow(ctx, `SELECT id FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, requirementID).Scan(&threadID); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]string{"run_id": runID, "state": state})
		_, err = tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,$4,'system','orbit','Orbit',$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, tenant, newID("msg"), threadID, messageType, message, requirementID, "run-state:"+runID+":"+state, payload, updated)
		return err
	})
}

func (s *Store) DetailForThread(ctx context.Context, tenant, threadID string) (*Detail, error) {
	var requirementID string
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT requirement_id FROM requirement_threads WHERE tenant_id=$1 AND id=$2`, tenant, threadID).Scan(&requirementID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Detail(ctx, tenant, requirementID)
}

func (s *Store) BindRuntimeSession(ctx context.Context, tenant, requirementID, sessionID string) error {
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE requirements SET runtime_session_id=$3,updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenant, requirementID, sessionID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func scanRequirement(row pgx.Row, v *Requirement) error {
	return row.Scan(&v.ID, &v.TenantID, &v.TeamID, &v.Title, &v.Objective, &v.Brief, &v.InitiatorType, &v.InitiatorID, &v.Status, &v.Health, &v.Priority, &v.CurrentStage, &v.AttentionReason, &v.RuntimeSessionID, &v.DeadlineAt, &v.BudgetUSD, &v.CostUSD, &v.CreatedAt, &v.UpdatedAt, &v.CompletedAt)
}
func scanThread(row pgx.Row, v *Thread) error {
	return row.Scan(&v.ID, &v.RequirementID, &v.Title, &v.Status, &v.Summary, &v.ContextVersion, &v.CreatedAt, &v.UpdatedAt)
}
func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
