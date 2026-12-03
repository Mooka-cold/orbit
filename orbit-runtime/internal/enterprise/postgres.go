package enterprise

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct{ pool *pgxpool.Pool }

type ImportResult struct {
	Tenants  int `json:"tenants"`
	Sessions int `json:"sessions"`
	Events   int `json:"events"`
}

func NewPostgresRepository(ctx context.Context, databaseURL string) (*PostgresRepository, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresRepository{pool: pool}, nil
}
func (p *PostgresRepository) Close() { p.pool.Close() }

// ImportLegacy copies the atomically-written development repository into the
// PostgreSQL fact source without replacing records that already exist. It is
// safe to run repeatedly during an upgrade.
func (p *PostgresRepository) ImportLegacy(ctx context.Context, source *Store) (ImportResult, error) {
	var result ImportResult
	tenants, err := source.ListTenants()
	if err != nil {
		return result, err
	}
	for _, tenant := range tenants {
		tag, err := p.pool.Exec(ctx, `INSERT INTO tenants(tenant_id,name,isolation_mode,created_at) VALUES($1,$2,$3,$4) ON CONFLICT (tenant_id) DO NOTHING`, tenant.ID, tenant.Name, tenant.IsolationMode, tenant.CreatedAt)
		if err != nil {
			return result, err
		}
		result.Tenants += int(tag.RowsAffected())
		sessions, err := source.ListSessions(tenant.ID)
		if err != nil {
			return result, err
		}
		err = p.tenantTx(ctx, tenant.ID, func(tx pgx.Tx) error {
			for _, session := range sessions {
				tag, err := tx.Exec(ctx, `INSERT INTO runtime_sessions(tenant_id,id,workspace_id,agent_id,title,model,state,runtime_generation,last_response,error,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (tenant_id,id) DO NOTHING`, session.TenantID, session.ID, session.WorkspaceID, session.AgentID, session.Title, session.Model, session.State, session.RuntimeGeneration, session.LastResponse, session.Error, session.CreatedAt, session.UpdatedAt)
				if err != nil {
					return err
				}
				result.Sessions += int(tag.RowsAffected())
				for _, event := range session.Events {
					tag, err = tx.Exec(ctx, `INSERT INTO dsh_events(tenant_id,session_id,seq,runtime_seq,event_type,data,recorded_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (tenant_id,session_id,seq) DO NOTHING`, session.TenantID, session.ID, event.Seq, event.RuntimeSeq, event.Type, event.Data, event.RecordedAt)
					if err != nil {
						return err
					}
					result.Events += int(tag.RowsAffected())
				}
			}
			return nil
		})
		if err != nil {
			return result, err
		}
	}
	return result, nil
}
func (p *PostgresRepository) tenantTx(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('orbit.tenant_id',$1,true)`, tenant); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (p *PostgresRepository) ListTenants() ([]*Tenant, error) {
	rows, err := p.pool.Query(context.Background(), `SELECT tenant_id,name,isolation_mode,created_at FROM tenants ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Tenant{}
	for rows.Next() {
		v := &Tenant{}
		if err := rows.Scan(&v.ID, &v.Name, &v.IsolationMode, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (p *PostgresRepository) CreateTenant(req CreateTenantRequest) (*Tenant, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("tenant name is required")
	}
	v := &Tenant{ID: newID("tenant"), Name: name, IsolationMode: "process", CreatedAt: time.Now().UTC()}
	_, err := p.pool.Exec(context.Background(), `INSERT INTO tenants(tenant_id,name,isolation_mode,created_at) VALUES($1,$2,$3,$4)`, v.ID, v.Name, v.IsolationMode, v.CreatedAt)
	return v, err
}
func (p *PostgresRepository) Tenant(id string) (*Tenant, error) {
	v := &Tenant{}
	err := p.pool.QueryRow(context.Background(), `SELECT tenant_id,name,isolation_mode,created_at FROM tenants WHERE tenant_id=$1`, id).Scan(&v.ID, &v.Name, &v.IsolationMode, &v.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTenantNotFound
	}
	return v, err
}
func (p *PostgresRepository) CreateSession(tenant string, req CreateSessionRequest, defaultModel string) (*Session, error) {
	if _, err := p.Tenant(tenant); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "New agent session"
	}
	workspace := strings.TrimSpace(req.WorkspaceID)
	if workspace == "" {
		workspace = "workspace_default"
	}
	agent := strings.TrimSpace(req.AgentID)
	if agent == "" {
		agent = "agent_default"
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = defaultModel
	}
	now := time.Now().UTC()
	v := &Session{ID: newID("session"), TenantID: tenant, WorkspaceID: workspace, AgentID: agent, Title: title, Model: model, State: SessionCreated, Events: []SessionEvent{}, CreatedAt: now, UpdatedAt: now}
	err := p.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `INSERT INTO runtime_sessions(tenant_id,id,workspace_id,agent_id,title,model,state,runtime_generation,last_response,error,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,0,'','',$8,$8)`, tenant, v.ID, workspace, agent, title, model, v.State, now)
		return err
	})
	return v, err
}
func (p *PostgresRepository) ListSessions(tenant string) ([]*Session, error) {
	ctx := context.Background()
	out := []*Session{}
	err := p.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM runtime_sessions WHERE tenant_id=$1 ORDER BY updated_at DESC`, tenant)
		if err != nil {
			return err
		}
		ids := []string{}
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
			v, err := p.sessionTx(ctx, tx, tenant, id, false)
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		return nil
	})
	return out, err
}
func (p *PostgresRepository) Session(tenant, id string) (*Session, error) {
	ctx := context.Background()
	var out *Session
	err := p.tenantTx(ctx, tenant, func(tx pgx.Tx) error { var err error; out, err = p.sessionTx(ctx, tx, tenant, id, false); return err })
	return out, err
}
func (p *PostgresRepository) UpdateSession(tenant, id string, fn func(*Session) error) (*Session, error) {
	ctx := context.Background()
	var out *Session
	err := p.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		v, err := p.sessionTx(ctx, tx, tenant, id, true)
		if err != nil {
			return err
		}
		if err := fn(v); err != nil {
			return err
		}
		v.UpdatedAt = time.Now().UTC()
		_, err = tx.Exec(ctx, `UPDATE runtime_sessions SET model=$3,state=$4,runtime_generation=$5,last_response=$6,error=$7,updated_at=$8 WHERE tenant_id=$1 AND id=$2`, tenant, id, v.Model, v.State, v.RuntimeGeneration, v.LastResponse, v.Error, v.UpdatedAt)
		out = v
		return err
	})
	return out, err
}
func (p *PostgresRepository) AppendEvent(tenant, id string, event SessionEvent) error {
	ctx := context.Background()
	return p.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		if _, err := p.sessionTx(ctx, tx, tenant, id, true); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq),0)+1 FROM dsh_events WHERE tenant_id=$1 AND session_id=$2`, tenant, id).Scan(&event.Seq); err != nil {
			return err
		}
		event.RecordedAt = time.Now().UTC()
		_, err := tx.Exec(ctx, `INSERT INTO dsh_events(tenant_id,session_id,seq,runtime_seq,event_type,data,recorded_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, tenant, id, event.Seq, event.RuntimeSeq, event.Type, event.Data, event.RecordedAt)
		return err
	})
}
func (p *PostgresRepository) sessionTx(ctx context.Context, tx pgx.Tx, tenant, id string, lock bool) (*Session, error) {
	query := `SELECT id,tenant_id,workspace_id,agent_id,title,model,state,runtime_generation,last_response,error,created_at,updated_at FROM runtime_sessions WHERE tenant_id=$1 AND id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	v := &Session{Events: []SessionEvent{}}
	if err := tx.QueryRow(ctx, query, tenant, id).Scan(&v.ID, &v.TenantID, &v.WorkspaceID, &v.AgentID, &v.Title, &v.Model, &v.State, &v.RuntimeGeneration, &v.LastResponse, &v.Error, &v.CreatedAt, &v.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT seq,COALESCE(runtime_seq,0),event_type,data,recorded_at FROM dsh_events WHERE tenant_id=$1 AND session_id=$2 ORDER BY seq`, tenant, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var event SessionEvent
		if err := rows.Scan(&event.Seq, &event.RuntimeSeq, &event.Type, &event.Data, &event.RecordedAt); err != nil {
			return nil, err
		}
		v.Events = append(v.Events, event)
	}
	return v, rows.Err()
}
