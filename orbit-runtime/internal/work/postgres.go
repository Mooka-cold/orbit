package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(ctx context.Context, databaseURL string) (*PostgresRepository, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	config.MaxConns = 12
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	return &PostgresRepository{pool: pool}, nil
}

func (p *PostgresRepository) Close() { p.pool.Close() }

func (p *PostgresRepository) Version(tenantID, workID string, version int) (*Version, error) {
	ctx := context.Background()
	var value Version
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var raw json.RawMessage
		if err := tx.QueryRow(ctx, `SELECT definition FROM work_versions WHERE tenant_id=$1 AND work_id=$2 AND version=$3`, tenantID, workID, version).Scan(&raw); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		return json.Unmarshal(raw, &value)
	})
	return &value, err
}

func (p *PostgresRepository) SaveStepCommit(value *StepCommit) error {
	ctx := context.Background()
	artifacts, _ := json.Marshal(value.ArtifactIDs)
	return p.tenantTx(ctx, value.TenantID, func(tx pgx.Tx) error {
		if value.FencingToken > 0 {
			var valid bool
			if err := tx.QueryRow(ctx, `SELECT fencing_token=$3 AND lease_until>now() FROM work_runs WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, value.TenantID, value.RunID, value.FencingToken).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return errors.New("run lease lost before evidence commit")
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO step_commits(tenant_id,id,run_id,step_run_id,attempt,input_hash,output,artifact_ids,idempotency_key,fencing_token,committed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(tenant_id,step_run_id,attempt) DO NOTHING`, value.TenantID, value.ID, value.RunID, value.StepRunID, value.Attempt, nilIfEmpty(value.InputHash), nullableJSON(value.Output), artifacts, nilIfEmpty(value.IdempotencyKey), value.FencingToken, value.CommittedAt)
		return err
	})
}
func (p *PostgresRepository) SaveCheckpoint(value *RunCheckpoint) error {
	ctx := context.Background()
	return p.tenantTx(ctx, value.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO run_checkpoints(tenant_id,id,run_id,step_run_id,kind,reason,payload,safe_to_resume,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, value.TenantID, value.ID, value.RunID, nilIfEmpty(value.StepRunID), value.Kind, value.Reason, value.Payload, value.SafeToResume, value.CreatedAt)
		return err
	})
}
func (p *PostgresRepository) ListCheckpoints(tenantID, runID string) ([]RunCheckpoint, error) {
	ctx := context.Background()
	out := []RunCheckpoint{}
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,tenant_id,run_id,COALESCE(step_run_id,''),kind,reason,payload,safe_to_resume,created_at FROM run_checkpoints WHERE tenant_id=$1 AND run_id=$2 ORDER BY created_at`, tenantID, runID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v RunCheckpoint
			if err := rows.Scan(&v.ID, &v.TenantID, &v.RunID, &v.StepRunID, &v.Kind, &v.Reason, &v.Payload, &v.SafeToResume, &v.CreatedAt); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}
func (p *PostgresRepository) Receipt(tenant, provider, key string) (*SideEffectReceipt, error) {
	ctx := context.Background()
	var value SideEffectReceipt
	err := p.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id,tenant_id,run_id,step_run_id,provider,idempotency_key,request_hash,state,receipt,created_at FROM side_effect_receipts WHERE tenant_id=$1 AND provider=$2 AND idempotency_key=$3`, tenant, provider, key).Scan(&value.ID, &value.TenantID, &value.RunID, &value.StepRunID, &value.Provider, &value.IdempotencyKey, &value.RequestHash, &value.State, &value.Receipt, &value.CreatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &value, err
}
func (p *PostgresRepository) SaveReceipt(value *SideEffectReceipt) error {
	ctx := context.Background()
	return p.tenantTx(ctx, value.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO side_effect_receipts(tenant_id,id,run_id,step_run_id,provider,idempotency_key,request_hash,state,receipt,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(tenant_id,provider,idempotency_key) DO UPDATE SET state=EXCLUDED.state,receipt=EXCLUDED.receipt,request_hash=EXCLUDED.request_hash`, value.TenantID, value.ID, value.RunID, value.StepRunID, value.Provider, value.IdempotencyKey, value.RequestHash, value.State, value.Receipt, value.CreatedAt)
		return err
	})
}

func (p *PostgresRepository) tenantTx(ctx context.Context, tenantID string, fn func(pgx.Tx) error) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('orbit.tenant_id',$1,true)`, tenantID); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *PostgresRepository) ensureTenant(ctx context.Context, tenantID string) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO tenants(tenant_id,name) VALUES($1,$1) ON CONFLICT DO NOTHING`, tenantID)
	return err
}

func (p *PostgresRepository) CreateDraft(tenantID string, req CreateDraftRequest) (*Work, error) {
	prompt := stringsTrim(req.Prompt)
	if prompt == "" {
		return nil, errors.New("work prompt is required")
	}
	name := stringsTrim(req.Name)
	if name == "" {
		name = deriveName(prompt)
	}
	owner := stringsTrim(req.OwnerAgentID)
	if owner == "" {
		owner = "agent_ops"
	}
	now := time.Now().UTC()
	inputs, outputs := defaultPorts()
	w := &Work{ID: newID("work"), TenantID: tenantID, Name: name, Objective: prompt, Prompt: prompt, OwnerAgentID: owner, Status: StatusDraft, BudgetUSD: 5, DeadlineMinutes: 30, Steps: defaultSteps(), InputPorts: inputs, OutputPorts: outputs, Triggers: []Trigger{{ID: newID("trigger"), Type: "manual", Enabled: true, CreatedAt: now}}, CreatedAt: now, UpdatedAt: now}
	definition, _ := json.Marshal(w)
	ctx := context.Background()
	if err := p.ensureTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO works(tenant_id,id,name,objective,prompt,owner_agent_id,approval_user_id,status,current_version,budget_usd,deadline_minutes,draft_definition,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,NULL,$7,0,$8,$9,$10,$11,$11)`, tenantID, w.ID, w.Name, w.Objective, w.Prompt, w.OwnerAgentID, w.Status, w.BudgetUSD, w.DeadlineMinutes, definition, now)
		return err
	})
	return w, err
}

func (p *PostgresRepository) ListWorks(tenantID string) ([]*Work, error) {
	ctx := context.Background()
	var out []*Work
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT draft_definition FROM works WHERE tenant_id=$1 ORDER BY updated_at DESC`, tenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			var w Work
			if err := json.Unmarshal(raw, &w); err != nil {
				return err
			}
			out = append(out, &w)
		}
		return rows.Err()
	})
	return out, err
}

func (p *PostgresRepository) Work(tenantID, id string) (*Work, error) {
	ctx := context.Background()
	var out *Work
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT draft_definition FROM works WHERE tenant_id=$1 AND id=$2`, tenantID, id).Scan(&raw); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var w Work
		if err := json.Unmarshal(raw, &w); err != nil {
			return err
		}
		out = &w
		return nil
	})
	return out, err
}

func (p *PostgresRepository) Update(tenantID, id string, req UpdateRequest) (*Work, error) {
	ctx := context.Background()
	var out *Work
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		w, err := p.workTx(ctx, tx, tenantID, id, true)
		if err != nil {
			return err
		}
		if w.Status != StatusDraft {
			return errors.New("only draft work can be edited")
		}
		if req.Name != nil {
			w.Name = stringsTrim(*req.Name)
		}
		if req.Objective != nil {
			w.Objective = stringsTrim(*req.Objective)
		}
		if req.OwnerAgentID != nil {
			w.OwnerAgentID = stringsTrim(*req.OwnerAgentID)
		}
		if req.PlanningSessionID != nil {
			w.PlanningSessionID = *req.PlanningSessionID
		}
		if req.ApprovalUserID != nil {
			w.ApprovalUserID = *req.ApprovalUserID
		}
		if req.BudgetUSD != nil {
			w.BudgetUSD = *req.BudgetUSD
		}
		if req.DeadlineMinutes != nil {
			w.DeadlineMinutes = *req.DeadlineMinutes
		}
		if req.Steps != nil {
			w.Steps = *req.Steps
		}
		if req.InputPorts != nil {
			w.InputPorts = *req.InputPorts
		}
		if req.OutputPorts != nil {
			w.OutputPorts = *req.OutputPorts
		}
		if req.Triggers != nil {
			w.Triggers = *req.Triggers
		}
		if w.Name == "" || len(w.Steps) == 0 {
			return errors.New("name and at least one step are required")
		}
		w.UpdatedAt = time.Now().UTC()
		if err := p.saveWorkTx(ctx, tx, w); err != nil {
			return err
		}
		out = w
		return nil
	})
	return out, err
}

func (p *PostgresRepository) Publish(tenantID, id string) (*Work, error) {
	ctx := context.Background()
	var out *Work
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		w, err := p.workTx(ctx, tx, tenantID, id, true)
		if err != nil {
			return err
		}
		if w.Status != StatusDraft {
			return errors.New("only a draft can be published")
		}
		w.CurrentVersion++
		w.Status = StatusPublished
		w.UpdatedAt = time.Now().UTC()
		v := Version{TenantID: tenantID, WorkID: w.ID, Version: w.CurrentVersion, Name: w.Name, Objective: w.Objective, OwnerAgentID: w.OwnerAgentID, BudgetUSD: w.BudgetUSD, DeadlineMinutes: w.DeadlineMinutes, Steps: w.Steps, InputPorts: w.InputPorts, OutputPorts: w.OutputPorts, PublishedAt: w.UpdatedAt}
		raw, _ := json.Marshal(v)
		if _, err := tx.Exec(ctx, `INSERT INTO work_versions(tenant_id,work_id,version,definition,published_at) VALUES($1,$2,$3,$4,$5)`, tenantID, id, v.Version, raw, v.PublishedAt); err != nil {
			return err
		}
		if err := p.saveWorkTx(ctx, tx, w); err != nil {
			return err
		}
		out = w
		return nil
	})
	return out, err
}

func (p *PostgresRepository) CreateRun(tenantID, workID string, req StartRunRequest) (*Run, error) {
	ctx := context.Background()
	var out *Run
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		w, err := p.workTx(ctx, tx, tenantID, workID, false)
		if err != nil {
			return err
		}
		if w.Status != StatusPublished {
			return errors.New("work must be published")
		}
		if req.IdempotencyKey != "" {
			var existing string
			err := tx.QueryRow(ctx, `SELECT id FROM work_runs WHERE tenant_id=$1 AND work_id=$2 AND idempotency_key=$3`, tenantID, workID, req.IdempotencyKey).Scan(&existing)
			if err == nil {
				out, err = p.runTx(ctx, tx, tenantID, existing, false)
				return err
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		trigger := req.TriggerType
		if trigger == "" {
			trigger = "manual"
		}
		now := time.Now().UTC()
		r := &Run{ID: newID("wrun"), TenantID: tenantID, WorkID: workID, WorkVersion: w.CurrentVersion, OwnerAgentID: w.OwnerAgentID, State: RunQueued, TriggerType: trigger, IdempotencyKey: req.IdempotencyKey, Input: bindInput(req.Input, req.InputBindings, req.OutputBindings), InputBindings: req.InputBindings, OutputBindings: req.OutputBindings, Artifacts: []Artifact{}, CreatedAt: now, UpdatedAt: now}
		if req.DeferStart {
			r.State = RunPlanning
		}
		var runInput struct {
			RequirementID string `json:"requirement_id"`
		}
		_ = json.Unmarshal(r.Input, &runInput)
		for _, d := range w.Steps {
			r.Steps = append(r.Steps, StepRun{ID: newID("step"), DefinitionID: d.ID, Name: d.Name, Kind: d.Kind, Skill: d.Skill, AgentID: d.AgentID, Role: d.Role, State: "pending"})
		}
		var key any
		if r.IdempotencyKey != "" {
			key = r.IdempotencyKey
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_runs(tenant_id,id,work_id,work_version,owner_agent_id,state,trigger_type,idempotency_key,input,error,cost_usd,created_at,updated_at,requirement_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'',0,$10,$10,$11)`, tenantID, r.ID, workID, r.WorkVersion, r.OwnerAgentID, r.State, r.TriggerType, key, r.Input, now, nilIfEmpty(runInput.RequirementID)); err != nil {
			return err
		}
		for index, step := range r.Steps {
			if _, err := tx.Exec(ctx, `INSERT INTO step_runs(tenant_id,id,run_id,definition_id,name,kind,skill,state,step_index,agent_id,role) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, tenantID, step.ID, r.ID, step.DefinitionID, step.Name, step.Kind, nilIfEmpty(step.Skill), step.State, index, step.AgentID, step.Role); err != nil {
				return err
			}
		}
		out = r
		return nil
	})
	return out, err
}

func (p *PostgresRepository) Run(tenantID, id string) (*Run, error) {
	ctx := context.Background()
	var out *Run
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error { var err error; out, err = p.runTx(ctx, tx, tenantID, id, false); return err })
	return out, err
}

func (p *PostgresRepository) ListRuns(tenantID, workID string) ([]*Run, error) {
	ctx := context.Background()
	var out []*Run
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		query := `SELECT id FROM work_runs WHERE tenant_id=$1`
		args := []any{tenantID}
		if workID != "" {
			query += ` AND work_id=$2`
			args = append(args, workID)
		}
		query += ` ORDER BY created_at DESC`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			r, err := p.runTx(ctx, tx, tenantID, id, false)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

func (p *PostgresRepository) ListRunnableRuns() ([]*Run, error) {
	ctx := context.Background()
	tenants, err := p.tenants(ctx)
	if err != nil {
		return nil, err
	}
	var out []*Run
	for _, tenant := range tenants {
		runs, err := p.ListRuns(tenant, "")
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			if run.State == RunQueued || run.State == RunRunning {
				out = append(out, run)
			}
		}
	}
	return out, nil
}

func (p *PostgresRepository) CreateTrigger(tenantID, workID string, req CreateTriggerRequest) (*Trigger, string, error) {
	if req.Type != "webhook" && req.Type != "cron" {
		return nil, "", errors.New("trigger type must be webhook or cron")
	}
	if req.Type == "cron" && !cronValid(req.Cron) {
		return nil, "", errors.New("cron must contain five fields using *, */n, or integers")
	}
	ctx := context.Background()
	secret, keyHash := "", ""
	if req.Type == "webhook" {
		secret = newID("whsec")
		sum := sha256.Sum256([]byte(secret))
		keyHash = hex.EncodeToString(sum[:])
	}
	var out *Trigger
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		w, err := p.workTx(ctx, tx, tenantID, workID, true)
		if err != nil {
			return err
		}
		t := Trigger{ID: newID("trigger"), Type: req.Type, Cron: req.Cron, SecretHash: keyHash, Enabled: true, Input: req.Input, InputBindings: req.InputBindings, OutputBindings: req.OutputBindings, CreatedAt: time.Now().UTC()}
		if secret != "" {
			t.SecretHint = secret[len(secret)-6:]
		}
		config, _ := json.Marshal(map[string]any{"input": json.RawMessage(req.Input), "input_bindings": req.InputBindings, "output_bindings": req.OutputBindings})
		if _, err := tx.Exec(ctx, `INSERT INTO triggers(tenant_id,id,work_id,trigger_type,cron_expr,secret_hash,enabled,created_at,configuration) VALUES($1,$2,$3,$4,$5,$6,true,$7,$8)`, tenantID, t.ID, workID, t.Type, nilIfEmpty(t.Cron), nilIfEmpty(t.SecretHash), t.CreatedAt, config); err != nil {
			return err
		}
		if t.Type == "webhook" {
			if _, err := tx.Exec(ctx, `INSERT INTO webhook_routes(trigger_id,tenant_id,work_id,key_hash) VALUES($1,$2,$3,$4)`, t.ID, tenantID, workID, keyHash); err != nil {
				return err
			}
		}
		w.Triggers = append(w.Triggers, t)
		w.UpdatedAt = time.Now().UTC()
		if err := p.saveWorkTx(ctx, tx, w); err != nil {
			return err
		}
		out = &t
		return nil
	})
	return out, secret, err
}

func (p *PostgresRepository) ClaimDueCron(ctx context.Context, now time.Time) ([]CronFire, error) {
	rows, err := p.pool.Query(ctx, `SELECT tenant_id FROM tenants ORDER BY tenant_id`)
	if err != nil {
		return nil, err
	}
	var tenants []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		tenants = append(tenants, t)
	}
	rows.Close()
	var out []CronFire
	for _, tenant := range tenants {
		err = p.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
			rs, e := tx.Query(ctx, `SELECT id,work_id,cron_expr,configuration FROM triggers WHERE tenant_id=$1 AND trigger_type='cron' AND enabled AND (last_fired_at IS NULL OR last_fired_at < date_trunc('minute',$2::timestamptz)) FOR UPDATE SKIP LOCKED`, tenant, now)
			if e != nil {
				return e
			}
			defer rs.Close()
			for rs.Next() {
				var id, workID, expr string
				var raw []byte
				if e := rs.Scan(&id, &workID, &expr, &raw); e != nil {
					return e
				}
				if !cronMatches(expr, now) {
					continue
				}
				var c struct {
					Input          json.RawMessage `json:"input"`
					InputBindings  []InputBinding  `json:"input_bindings"`
					OutputBindings []OutputBinding `json:"output_bindings"`
				}
				_ = json.Unmarshal(raw, &c)
				if _, e = tx.Exec(ctx, `UPDATE triggers SET last_fired_at=$3 WHERE tenant_id=$1 AND id=$2`, tenant, id, now); e != nil {
					return e
				}
				out = append(out, CronFire{TenantID: tenant, WorkID: workID, TriggerID: id, Input: c.Input, InputBindings: c.InputBindings, OutputBindings: c.OutputBindings, ScheduledAt: now})
			}
			return rs.Err()
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func cronMatches(expr string, now time.Time) bool {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return false
	}
	return cronField(fields[0], now.Minute(), 0, 59) && cronField(fields[1], now.Hour(), 0, 23) && cronField(fields[2], now.Day(), 1, 31) && cronField(fields[3], int(now.Month()), 1, 12) && cronField(fields[4], int(now.Weekday()), 0, 6)
}
func cronValid(expr string) bool {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return false
	}
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}
	for i, f := range fields {
		if f == "*" {
			continue
		}
		if strings.HasPrefix(f, "*/") {
			n, e := strconv.Atoi(strings.TrimPrefix(f, "*/"))
			if e != nil || n <= 0 {
				return false
			}
			continue
		}
		n, e := strconv.Atoi(f)
		if e != nil || n < bounds[i][0] || n > bounds[i][1] {
			return false
		}
	}
	return true
}
func cronField(field string, value, min, max int) bool {
	if field == "*" {
		return true
	}
	if strings.HasPrefix(field, "*/") {
		n, e := strconv.Atoi(strings.TrimPrefix(field, "*/"))
		return e == nil && n > 0 && (value-min)%n == 0
	}
	n, e := strconv.Atoi(field)
	return e == nil && n >= min && n <= max && n == value
}

func (p *PostgresRepository) ResolveWebhook(triggerID string) (*WebhookRoute, error) {
	var route WebhookRoute
	err := p.pool.QueryRow(context.Background(), `SELECT tenant_id,work_id,trigger_id,key_hash FROM webhook_routes WHERE trigger_id=$1`, triggerID).Scan(&route.TenantID, &route.WorkID, &route.TriggerID, &route.KeyHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &route, err
}

func (p *PostgresRepository) UpdateRun(tenantID, id string, fn func(*Run) error) (*Run, error) {
	return p.updateRun(tenantID, id, 0, false, fn)
}

func (p *PostgresRepository) UpdateRunFenced(tenantID, id string, fence int64, fn func(*Run) error) (*Run, error) {
	return p.updateRun(tenantID, id, fence, true, fn)
}

func (p *PostgresRepository) updateRun(tenantID, id string, fence int64, fenced bool, fn func(*Run) error) (*Run, error) {
	ctx := context.Background()
	var out *Run
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var current int64
		if err := tx.QueryRow(ctx, `SELECT fencing_token FROM work_runs WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, tenantID, id).Scan(&current); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if fenced && current != fence {
			return errors.New("stale fencing token")
		}
		r, err := p.runTx(ctx, tx, tenantID, id, false)
		if err != nil {
			return err
		}
		if err := fn(r); err != nil {
			return err
		}
		if err := p.saveRunTx(ctx, tx, r); err != nil {
			return err
		}
		out = r
		return nil
	})
	return out, err
}

func (p *PostgresRepository) SaveApproval(a *Approval) error {
	ctx := context.Background()
	return p.tenantTx(ctx, a.TenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO approvals(tenant_id,id,run_id,step_run_id,state,requested_from,reason,decision_note,created_at,decided_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, a.TenantID, a.ID, a.RunID, a.StepRunID, a.State, nilIfEmpty(a.RequestedFrom), a.Reason, nilIfEmpty(a.DecisionNote), a.CreatedAt, a.DecidedAt)
		return err
	})
}

// DecideRunApproval changes the approval and runnable state in one transaction;
// a server restart cannot leave an accepted approval with a permanently waiting run.
func (p *PostgresRepository) DecideRunApproval(tenantID, approvalID string, request DecideRequest) (*Approval, *Run, error) {
	if request.Decision != "approved" && request.Decision != "rejected" {
		return nil, nil, errors.New("decision must be approved or rejected")
	}
	ctx := context.Background()
	var approval Approval
	var run *Run
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		// Discover the run without locking approval first; all writers lock the
		// run before changing its approval to avoid reverse-order deadlocks.
		var runID string
		if err := tx.QueryRow(ctx, `SELECT run_id FROM approvals WHERE tenant_id=$1 AND id=$2`, tenantID, approvalID).Scan(&runID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var err error
		run, err = p.runTx(ctx, tx, tenantID, runID, true)
		if err != nil {
			return err
		}
		if run.State != RunAwaitingApproval || run.ApprovalID != approvalID {
			return errors.New("run is not awaiting this approval")
		}
		now := time.Now().UTC()
		err = tx.QueryRow(ctx, `UPDATE approvals SET state=$3,decision_note=$4,decided_at=$5 WHERE tenant_id=$1 AND id=$2 AND state='pending' RETURNING id,tenant_id,run_id,step_run_id,state,COALESCE(requested_from,''),reason,COALESCE(decision_note,''),created_at,decided_at`, tenantID, approvalID, request.Decision, request.Note, now).Scan(&approval.ID, &approval.TenantID, &approval.RunID, &approval.StepRunID, &approval.State, &approval.RequestedFrom, &approval.Reason, &approval.DecisionNote, &approval.CreatedAt, &approval.DecidedAt)
		if err != nil {
			return err
		}
		run.State = RunQueued
		if request.Decision == "rejected" {
			run.State = RunCancelled
			run.Error = "approval rejected"
			run.FinishedAt = &now
		}
		return p.saveRunTx(ctx, tx, run)
	})
	return &approval, run, err
}

func (p *PostgresRepository) Approval(tenantID, id string) (*Approval, error) {
	ctx := context.Background()
	var a Approval
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id,tenant_id,run_id,step_run_id,state,COALESCE(requested_from,''),reason,COALESCE(decision_note,''),created_at,decided_at FROM approvals WHERE tenant_id=$1 AND id=$2`, tenantID, id).Scan(&a.ID, &a.TenantID, &a.RunID, &a.StepRunID, &a.State, &a.RequestedFrom, &a.Reason, &a.DecisionNote, &a.CreatedAt, &a.DecidedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return &a, err
}

func (p *PostgresRepository) DecideApproval(tenantID, id, decision, note string) (*Approval, error) {
	if decision != "approved" && decision != "rejected" {
		return nil, errors.New("decision must be approved or rejected")
	}
	ctx := context.Background()
	var a Approval
	err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		err := tx.QueryRow(ctx, `UPDATE approvals SET state=$3,decision_note=$4,decided_at=$5 WHERE tenant_id=$1 AND id=$2 AND state='pending' RETURNING id,tenant_id,run_id,step_run_id,state,COALESCE(requested_from,''),reason,COALESCE(decision_note,''),created_at,decided_at`, tenantID, id, decision, note, now).Scan(&a.ID, &a.TenantID, &a.RunID, &a.StepRunID, &a.State, &a.RequestedFrom, &a.Reason, &a.DecisionNote, &a.CreatedAt, &a.DecidedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("approval not found or already decided")
		}
		return err
	})
	return &a, err
}

func (p *PostgresRepository) ClaimNext(ctx context.Context, workerID string, lease time.Duration) (*Run, int64, error) {
	tenants, err := p.tenants(ctx)
	if err != nil {
		return nil, 0, err
	}
	for _, tenantID := range tenants {
		var runID string
		var fence int64
		err := p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT id FROM work_runs WHERE tenant_id=$1 AND ((state='queued') OR (state='running' AND (lease_until IS NULL OR lease_until < now()))) AND available_at <= now() ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1`, tenantID).Scan(&runID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			return tx.QueryRow(ctx, `UPDATE work_runs SET lease_owner=$3,lease_until=now()+$4::interval,fencing_token=fencing_token+1,state='running',updated_at=now() WHERE tenant_id=$1 AND id=$2 RETURNING fencing_token`, tenantID, runID, workerID, interval(lease)).Scan(&fence)
		})
		if err != nil {
			return nil, 0, err
		}
		if runID != "" {
			run, err := p.Run(tenantID, runID)
			return run, fence, err
		}
	}
	return nil, 0, nil
}

func (p *PostgresRepository) Heartbeat(ctx context.Context, tenantID, runID string, fence int64, lease time.Duration) error {
	return p.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `UPDATE work_runs SET lease_until=now()+$4::interval,updated_at=now() WHERE tenant_id=$1 AND id=$2 AND fencing_token=$3 AND state='running' AND lease_until>now()`, tenantID, runID, fence, interval(lease))
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return errors.New("lease lost")
		}
		return nil
	})
}

func (p *PostgresRepository) workTx(ctx context.Context, tx pgx.Tx, tenantID, id string, lock bool) (*Work, error) {
	query := `SELECT draft_definition FROM works WHERE tenant_id=$1 AND id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	var raw []byte
	if err := tx.QueryRow(ctx, query, tenantID, id).Scan(&raw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var w Work
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

func (p *PostgresRepository) saveWorkTx(ctx context.Context, tx pgx.Tx, w *Work) error {
	raw, _ := json.Marshal(w)
	result, err := tx.Exec(ctx, `UPDATE works SET name=$3,objective=$4,prompt=$5,owner_agent_id=$6,approval_user_id=$7,status=$8,current_version=$9,budget_usd=$10,deadline_minutes=$11,draft_definition=$12,updated_at=$13 WHERE tenant_id=$1 AND id=$2`, w.TenantID, w.ID, w.Name, w.Objective, w.Prompt, w.OwnerAgentID, nilIfEmpty(w.ApprovalUserID), w.Status, w.CurrentVersion, w.BudgetUSD, w.DeadlineMinutes, raw, w.UpdatedAt)
	if err == nil && result.RowsAffected() != 1 {
		return ErrNotFound
	}
	return err
}

func (p *PostgresRepository) runTx(ctx context.Context, tx pgx.Tx, tenantID, id string, lock bool) (*Run, error) {
	query := `SELECT id,tenant_id,work_id,work_version,owner_agent_id,COALESCE(dsh_session_id,''),runtime_generation,state,trigger_type,COALESCE(idempotency_key,''),input,error,cost_usd,created_at,updated_at,finished_at FROM work_runs WHERE tenant_id=$1 AND id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	var r Run
	if err := tx.QueryRow(ctx, query, tenantID, id).Scan(&r.ID, &r.TenantID, &r.WorkID, &r.WorkVersion, &r.OwnerAgentID, &r.DSHSessionID, &r.RuntimeGeneration, &r.State, &r.TriggerType, &r.IdempotencyKey, &r.Input, &r.Error, &r.CostUSD, &r.CreatedAt, &r.UpdatedAt, &r.FinishedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	extractBindings(&r)
	rows, err := tx.Query(ctx, `SELECT id,definition_id,name,kind,COALESCE(skill,''),state,input,output,error,started_at,finished_at,agent_id,role,engine,session_id,attempt FROM step_runs WHERE tenant_id=$1 AND run_id=$2 ORDER BY step_index`, tenantID, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var step StepRun
		if err := rows.Scan(&step.ID, &step.DefinitionID, &step.Name, &step.Kind, &step.Skill, &step.State, &step.Input, &step.Output, &step.Error, &step.StartedAt, &step.FinishedAt, &step.AgentID, &step.Role, &step.Engine, &step.SessionID, &step.Attempt); err != nil {
			rows.Close()
			return nil, err
		}
		r.Steps = append(r.Steps, step)
	}
	rows.Close()
	artifactRows, err := tx.Query(ctx, `SELECT id,tenant_id,run_id,name,media_type,object_key,sha256,size,created_at FROM artifacts WHERE tenant_id=$1 AND run_id=$2 ORDER BY created_at`, tenantID, id)
	if err != nil {
		return nil, err
	}
	for artifactRows.Next() {
		var a Artifact
		if err := artifactRows.Scan(&a.ID, &a.TenantID, &a.RunID, &a.Name, &a.MediaType, &a.Path, &a.SHA256, &a.Size, &a.CreatedAt); err != nil {
			artifactRows.Close()
			return nil, err
		}
		r.Artifacts = append(r.Artifacts, a)
	}
	artifactRows.Close()
	_ = tx.QueryRow(ctx, `SELECT id FROM approvals WHERE tenant_id=$1 AND run_id=$2 ORDER BY created_at DESC LIMIT 1`, tenantID, id).Scan(&r.ApprovalID)
	return &r, nil
}

func bindInput(input json.RawMessage, inputs []InputBinding, outputs []OutputBinding) json.RawMessage {
	if len(inputs) == 0 && len(outputs) == 0 {
		return input
	}
	value := map[string]any{}
	if len(input) > 0 {
		_ = json.Unmarshal(input, &value)
	}
	value["input_bindings"] = inputs
	value["output_bindings"] = outputs
	encoded, _ := json.Marshal(value)
	return encoded
}

func extractBindings(r *Run) {
	var value struct {
		Inputs  []InputBinding  `json:"input_bindings"`
		Outputs []OutputBinding `json:"output_bindings"`
	}
	if json.Unmarshal(r.Input, &value) == nil {
		r.InputBindings, r.OutputBindings = value.Inputs, value.Outputs
	}
}

func (p *PostgresRepository) saveRunTx(ctx context.Context, tx pgx.Tx, r *Run) error {
	_, err := tx.Exec(ctx, `UPDATE work_runs SET state=$3,error=$4,cost_usd=$5,updated_at=$6,finished_at=$7,dsh_session_id=$8,runtime_generation=$9,input=$10,lease_owner=CASE WHEN $3 IN ('completed','failed','cancelled','awaiting_approval') THEN NULL ELSE lease_owner END,lease_until=CASE WHEN $3 IN ('completed','failed','cancelled','awaiting_approval') THEN NULL ELSE lease_until END WHERE tenant_id=$1 AND id=$2`, r.TenantID, r.ID, r.State, r.Error, r.CostUSD, time.Now().UTC(), r.FinishedAt, nilIfEmpty(r.DSHSessionID), r.RuntimeGeneration, r.Input)
	if err != nil {
		return err
	}
	for _, step := range r.Steps {
		if _, err := tx.Exec(ctx, `UPDATE step_runs SET state=$4,input=$5,output=$6,error=$7,started_at=$8,finished_at=$9,agent_id=$10,role=$11,engine=$12,session_id=$13,attempt=$14 WHERE tenant_id=$1 AND id=$2 AND run_id=$3`, r.TenantID, step.ID, r.ID, step.State, nullableJSON(step.Input), nullableJSON(step.Output), step.Error, step.StartedAt, step.FinishedAt, step.AgentID, step.Role, step.Engine, step.SessionID, step.Attempt); err != nil {
			return err
		}
	}
	for _, a := range r.Artifacts {
		if _, err := tx.Exec(ctx, `INSERT INTO artifacts(tenant_id,id,run_id,name,media_type,object_key,sha256,size,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(tenant_id,id) DO NOTHING`, a.TenantID, a.ID, a.RunID, a.Name, a.MediaType, a.Path, a.SHA256, a.Size, a.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (p *PostgresRepository) tenants(ctx context.Context) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT tenant_id FROM tenants ORDER BY tenant_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func nullableJSON(value json.RawMessage) any {
	if len(value) == 0 {
		return nil
	}
	return value
}
func interval(value time.Duration) string { return fmt.Sprintf("%f seconds", value.Seconds()) }
func stringsTrim(value string) string {
	start, end := 0, len(value)
	for start < end && (value[start] == ' ' || value[start] == '\n' || value[start] == '\t' || value[start] == '\r') {
		start++
	}
	for end > start && (value[end-1] == ' ' || value[end-1] == '\n' || value[end-1] == '\t' || value[end-1] == '\r') {
		end--
	}
	return value[start:end]
}
