package governance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PolicyBundle struct {
	ID         string          `json:"id"`
	TenantID   string          `json:"tenant_id"`
	Version    int             `json:"version"`
	State      string          `json:"state"`
	Definition json.RawMessage `json:"definition"`
	CreatedBy  string          `json:"created_by,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

func (s *Store) LoginAllowed(ctx context.Context, identity string) (bool, time.Duration, error) {
	sum := sha256.Sum256([]byte(identity))
	key := hex.EncodeToString(sum[:])
	var count int
	var started time.Time
	var blocked *time.Time
	err := s.pool.QueryRow(ctx, `SELECT attempt_count,window_started_at,blocked_until FROM login_throttle WHERE key_hash=$1`, key).Scan(&count, &started, &blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	now := time.Now().UTC()
	if blocked != nil && blocked.After(now) {
		return false, time.Until(*blocked), nil
	}
	if now.Sub(started) > 15*time.Minute {
		return true, 0, nil
	}
	return count < 8, 0, nil
}
func (s *Store) RecordLogin(ctx context.Context, identity string, success bool) error {
	sum := sha256.Sum256([]byte(identity))
	key := hex.EncodeToString(sum[:])
	if success {
		_, e := s.pool.Exec(ctx, `DELETE FROM login_throttle WHERE key_hash=$1`, key)
		return e
	}
	_, e := s.pool.Exec(ctx, `INSERT INTO login_throttle(key_hash,attempt_count,window_started_at) VALUES($1,1,now()) ON CONFLICT(key_hash) DO UPDATE SET attempt_count=CASE WHEN login_throttle.window_started_at < now()-interval '15 minutes' THEN 1 ELSE login_throttle.attempt_count+1 END,window_started_at=CASE WHEN login_throttle.window_started_at < now()-interval '15 minutes' THEN now() ELSE login_throttle.window_started_at END,blocked_until=CASE WHEN (CASE WHEN login_throttle.window_started_at < now()-interval '15 minutes' THEN 1 ELSE login_throttle.attempt_count+1 END)>=8 THEN now()+interval '15 minutes' ELSE NULL END`, key)
	return e
}

type AuditEvent struct {
	ID         int64           `json:"id"`
	TenantID   string          `json:"tenant_id"`
	ActorID    string          `json:"actor_id,omitempty"`
	Action     string          `json:"action"`
	TargetType string          `json:"target_type,omitempty"`
	TargetID   string          `json:"target_id,omitempty"`
	RequestID  string          `json:"request_id,omitempty"`
	Metadata   json.RawMessage `json:"metadata"`
	OccurredAt time.Time       `json:"occurred_at"`
}
type Usage struct {
	Metric string  `json:"metric"`
	Amount float64 `json:"amount"`
	Unit   string  `json:"unit"`
}
type Handoff struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	RunID        string          `json:"run_id"`
	SourceEngine string          `json:"source_engine"`
	TargetEngine string          `json:"target_engine"`
	State        string          `json:"state"`
	Manifest     json.RawMessage `json:"manifest"`
	CreatedAt    time.Time       `json:"created_at"`
	AcceptedAt   *time.Time      `json:"accepted_at,omitempty"`
}

type Store struct{ pool *pgxpool.Pool }

func New(ctx context.Context, databaseURL string) (*Store, error) {
	p, e := pgxpool.New(ctx, databaseURL)
	if e != nil {
		return nil, e
	}
	if e = p.Ping(ctx); e != nil {
		p.Close()
		return nil, e
	}
	return &Store{p}, nil
}
func (s *Store) Close() { s.pool.Close() }
func (s *Store) tx(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SELECT set_config('orbit.tenant_id',$1,true)`, tenant); e != nil {
		return e
	}
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

func (s *Store) Policies(ctx context.Context, tenant string) ([]PolicyBundle, error) {
	var out []PolicyBundle
	e := s.tx(ctx, tenant, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT id,tenant_id,version,state,definition,COALESCE(created_by,''),created_at FROM policy_bundles WHERE tenant_id=$1 ORDER BY version DESC`, tenant)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v PolicyBundle
			if e := rows.Scan(&v.ID, &v.TenantID, &v.Version, &v.State, &v.Definition, &v.CreatedBy, &v.CreatedAt); e != nil {
				return e
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, e
}
func (s *Store) CreatePolicy(ctx context.Context, tenant, actor string, definition json.RawMessage) (*PolicyBundle, error) {
	if !json.Valid(definition) {
		return nil, errors.New("policy definition must be JSON")
	}
	v := &PolicyBundle{ID: "policy_" + time.Now().UTC().Format("20060102150405.000000000"), TenantID: tenant, State: "active", Definition: definition, CreatedBy: actor, CreatedAt: time.Now().UTC()}
	e := s.tx(ctx, tenant, func(tx pgx.Tx) error {
		if e := tx.QueryRow(ctx, `SELECT COALESCE(max(version),0)+1 FROM policy_bundles WHERE tenant_id=$1`, tenant).Scan(&v.Version); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE policy_bundles SET state='superseded' WHERE tenant_id=$1 AND state='active'`, tenant)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO policy_bundles(tenant_id,id,version,state,definition,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, tenant, v.ID, v.Version, v.State, v.Definition, actor, v.CreatedAt)
		return e
	})
	return v, e
}
func (s *Store) Audit(ctx context.Context, e AuditEvent) error {
	if len(e.Metadata) == 0 {
		e.Metadata = json.RawMessage(`{}`)
	}
	return s.tx(ctx, e.TenantID, func(tx pgx.Tx) error {
		_, x := tx.Exec(ctx, `INSERT INTO audit_events(tenant_id,actor_id,event_type,resource_type,resource_id,payload,action,target_type,target_id,request_id,metadata,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$3,$4,$5,$7,$6,now())`, e.TenantID, e.ActorID, e.Action, e.TargetType, e.TargetID, e.Metadata, e.RequestID)
		return x
	})
}
func (s *Store) Audits(ctx context.Context, tenant string) ([]AuditEvent, error) {
	var out []AuditEvent
	e := s.tx(ctx, tenant, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT id,tenant_id,COALESCE(actor_id,''),COALESCE(action,event_type),COALESCE(target_type,resource_type),COALESCE(target_id,resource_id),COALESCE(request_id,''),COALESCE(metadata,payload),COALESCE(occurred_at,created_at) FROM audit_events WHERE tenant_id=$1 ORDER BY id DESC LIMIT 200`, tenant)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v AuditEvent
			if e := rows.Scan(&v.ID, &v.TenantID, &v.ActorID, &v.Action, &v.TargetType, &v.TargetID, &v.RequestID, &v.Metadata, &v.OccurredAt); e != nil {
				return e
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, e
}
func (s *Store) Usage(ctx context.Context, tenant string) ([]Usage, error) {
	var out []Usage
	e := s.tx(ctx, tenant, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT metric,sum(amount)::float8,unit FROM usage_ledger WHERE tenant_id=$1 GROUP BY metric,unit ORDER BY metric`, tenant)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v Usage
			if e := rows.Scan(&v.Metric, &v.Amount, &v.Unit); e != nil {
				return e
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, e
}
func (s *Store) RecordUsage(ctx context.Context, tenant, run, agent, metric, unit string, amount float64) error {
	return s.tx(ctx, tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO usage_ledger(tenant_id,run_id,agent_id,metric,amount,unit) VALUES($1,$2,$3,$4,$5,$6)`, tenant, run, agent, metric, amount, unit)
		return e
	})
}
func (s *Store) CreateHandoff(ctx context.Context, tenant, run, target string, manifest json.RawMessage) (*Handoff, error) {
	v := &Handoff{ID: "handoff_" + time.Now().UTC().Format("20060102150405.000000000"), TenantID: tenant, RunID: run, SourceEngine: "deepseek-harness", TargetEngine: target, State: "ready", Manifest: manifest, CreatedAt: time.Now().UTC()}
	e := s.tx(ctx, tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO handoff_manifests(tenant_id,id,run_id,source_engine,target_engine,state,manifest,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, tenant, v.ID, run, v.SourceEngine, target, v.State, manifest, v.CreatedAt)
		return e
	})
	return v, e
}
func (s *Store) AcceptHandoff(ctx context.Context, tenant, id string) (*Handoff, error) {
	var v Handoff
	e := s.tx(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `UPDATE handoff_manifests SET state='accepted',accepted_at=now() WHERE tenant_id=$1 AND id=$2 RETURNING id,tenant_id,run_id,source_engine,target_engine,state,manifest,created_at,accepted_at`, tenant, id).Scan(&v.ID, &v.TenantID, &v.RunID, &v.SourceEngine, &v.TargetEngine, &v.State, &v.Manifest, &v.CreatedAt, &v.AcceptedAt)
	})
	return &v, e
}
