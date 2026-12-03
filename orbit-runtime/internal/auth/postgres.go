package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresStore{pool: pool}, nil
}
func (s *PostgresStore) Close() { s.pool.Close() }

func (s *PostgresStore) tenantTx(ctx context.Context, tenantID string, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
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

func (s *PostgresStore) NeedsSetup() (bool, error) {
	var complete bool
	err := s.pool.QueryRow(context.Background(), `SELECT setup_complete FROM installation_state WHERE singleton=true`).Scan(&complete)
	return !complete, err
}

func (s *PostgresStore) Setup(tenantID, email, name, password string) (*PublicUser, error) {
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, `INSERT INTO tenants(tenant_id,name) VALUES($1,$1) ON CONFLICT DO NOTHING`, tenantID); err != nil {
		return nil, err
	}
	var out *PublicUser
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var complete bool
		if err := tx.QueryRow(ctx, `SELECT setup_complete FROM installation_state WHERE singleton=true FOR UPDATE`).Scan(&complete); err != nil {
			return err
		}
		if complete {
			return ErrSetupComplete
		}
		user, err := s.createUserTx(ctx, tx, tenantID, email, name, password, RolePlatformAdmin)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE installation_state SET setup_complete=true,updated_at=now() WHERE singleton=true`); err != nil {
			return err
		}
		out = user
		return nil
	})
	return out, err
}

func (s *PostgresStore) CreateUser(tenantID, email, name, password string, role Role) (*PublicUser, error) {
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, `INSERT INTO tenants(tenant_id,name) VALUES($1,$1) ON CONFLICT DO NOTHING`, tenantID); err != nil {
		return nil, err
	}
	var out *PublicUser
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		out, err = s.createUserTx(ctx, tx, tenantID, email, name, password, role)
		return err
	})
	return out, err
}

func (s *PostgresStore) createUserTx(ctx context.Context, tx pgx.Tx, tenantID, email, name, password string, role Role) (*PublicUser, error) {
	tenantID = strings.TrimSpace(tenantID)
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if tenantID == "" || email == "" || !strings.Contains(email, "@") {
		return nil, errors.New("tenant and valid email are required")
	}
	if len(password) < 10 {
		return nil, errors.New("password must be at least 10 characters")
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}
	if role != RolePlatformAdmin && role != RoleTenantAdmin && role != RoleMember {
		role = RoleMember
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	hash := pbkdf2([]byte(password), salt, iterations, 32)
	u := &User{ID: randomID("usr"), TenantID: tenantID, Email: email, Name: name, Role: role, PasswordSalt: base64.RawStdEncoding.EncodeToString(salt), PasswordHash: base64.RawStdEncoding.EncodeToString(hash), CreatedAt: time.Now().UTC()}
	if _, err := tx.Exec(ctx, `INSERT INTO login_identities(email,tenant_id,user_id) VALUES($1,$2,$3)`, email, tenantID, u.ID); err != nil {
		if pgErr, ok := err.(*pgconn.PgError); ok && pgErr.Code == "23505" {
			return nil, ErrEmailExists
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users(tenant_id,id,email,name,role,password_salt,password_hash,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, tenantID, u.ID, email, name, role, u.PasswordSalt, u.PasswordHash, u.CreatedAt); err != nil {
		return nil, err
	}
	p := public(u)
	return &p, nil
}

func (s *PostgresStore) Login(email, password string) (string, *Session, error) {
	ctx := context.Background()
	email = strings.ToLower(strings.TrimSpace(email))
	var tenantID, userID string
	if err := s.pool.QueryRow(ctx, `SELECT tenant_id,user_id FROM login_identities WHERE email=$1`, email).Scan(&tenantID, &userID); err != nil {
		return "", nil, ErrInvalidCredentials
	}
	var found User
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id,tenant_id,email,name,role,password_salt,password_hash,created_at FROM users WHERE tenant_id=$1 AND id=$2`, tenantID, userID).Scan(&found.ID, &found.TenantID, &found.Email, &found.Name, &found.Role, &found.PasswordSalt, &found.PasswordHash, &found.CreatedAt)
	})
	if err != nil || !verify(&found, password) {
		return "", nil, ErrInvalidCredentials
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest := tokenDigest(token)
	expires := time.Now().UTC().Add(sessionTTL)
	err = s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_sessions(tenant_id,token_hash,user_id,expires_at) VALUES($1,$2,$3,$4)`, tenantID, digest, userID, expires); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO session_index(token_hash,tenant_id) VALUES($1,$2)`, digest, tenantID)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return token, &Session{User: public(&found), ExpiresAt: expires}, nil
}

func (s *PostgresStore) Authenticate(token string) (*Session, error) {
	ctx := context.Background()
	digest := tokenDigest(token)
	var tenantID string
	if err := s.pool.QueryRow(ctx, `SELECT tenant_id FROM session_index WHERE token_hash=$1`, digest).Scan(&tenantID); err != nil {
		return nil, ErrInvalidSession
	}
	var u User
	var expires time.Time
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT u.id,u.tenant_id,u.email,u.name,u.role,u.created_at,s.expires_at FROM auth_sessions s JOIN users u ON u.tenant_id=s.tenant_id AND u.id=s.user_id WHERE s.tenant_id=$1 AND s.token_hash=$2`, tenantID, digest).Scan(&u.ID, &u.TenantID, &u.Email, &u.Name, &u.Role, &u.CreatedAt, &expires)
	})
	if err != nil || time.Now().UTC().After(expires) {
		s.Logout(token)
		return nil, ErrInvalidSession
	}
	return &Session{User: public(&u), ExpiresAt: expires}, nil
}

func (s *PostgresStore) Logout(token string) {
	ctx := context.Background()
	digest := tokenDigest(token)
	var tenantID string
	if err := s.pool.QueryRow(ctx, `SELECT tenant_id FROM session_index WHERE token_hash=$1`, digest).Scan(&tenantID); err != nil {
		return
	}
	_ = s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM auth_sessions WHERE tenant_id=$1 AND token_hash=$2`, tenantID, digest); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM session_index WHERE token_hash=$1`, digest)
		return err
	})
}

func (s *PostgresStore) ListUsers(tenantID string, all bool) ([]PublicUser, error) {
	ctx := context.Background()
	tenants := []string{tenantID}
	if all {
		rows, err := s.pool.Query(ctx, `SELECT tenant_id FROM tenants ORDER BY tenant_id`)
		if err != nil {
			return nil, err
		}
		tenants = nil
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			tenants = append(tenants, id)
		}
		rows.Close()
	}
	var out []PublicUser
	for _, id := range tenants {
		err := s.tenantTx(ctx, id, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT id,tenant_id,email,name,role,created_at FROM users WHERE tenant_id=$1`, id)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var u PublicUser
				if err := rows.Scan(&u.ID, &u.TenantID, &u.Email, &u.Name, &u.Role, &u.CreatedAt); err != nil {
					return err
				}
				out = append(out, u)
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}
