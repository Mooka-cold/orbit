// Package registry stores governed Skill manifests and issues short-lived,
// argument-bound capabilities. Execution remains in Orbit's broker/worker.
package registry

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Manifest struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"` // source | skill | renderer | sink
	DisplayName  string          `json:"display_name"`
	Description  string          `json:"description"`
	Version      string          `json:"version"`
	Risk         string          `json:"risk"`
	SideEffect   string          `json:"side_effect"`
	Permissions  []string        `json:"permissions"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema"`
	UISchema     json.RawMessage `json:"ui_schema,omitempty"`
	AuthSchema   json.RawMessage `json:"auth_schema,omitempty"`
	DataClasses  []string        `json:"data_classes,omitempty"`
	Runtime      string          `json:"runtime"`
	Visibility   string          `json:"visibility"`
	CostUSD      float64         `json:"cost_usd"`
	Health       string          `json:"health"`
	Builtin      bool            `json:"builtin"`
	CreatedAt    time.Time       `json:"created_at"`
}

type CapabilityClaims struct {
	TenantID      string    `json:"tenant_id"`
	RunID         string    `json:"run_id"`
	AgentID       string    `json:"agent_id,omitempty"`
	WorkspaceID   string    `json:"workspace_id,omitempty"`
	Skill         string    `json:"skill"`
	ArgumentHash  string    `json:"argument_hash"`
	PolicyVersion string    `json:"policy_version"`
	ExpiresAt     time.Time `json:"expires_at"`
}
type Store struct {
	root string
	key  []byte
	pool *pgxpool.Pool
	mu   sync.Mutex
}

func NewPostgresStore(ctx context.Context, databaseURL string, key []byte) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if len(key) < 32 {
		pool.Close()
		return nil, errors.New("registry signing key must be at least 32 bytes")
	}
	s := &Store{key: append([]byte(nil), key...), pool: pool}
	if err := s.ensureBuiltins(); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func NewStore(root string, key []byte) (*Store, error) {
	dir := filepath.Join(root, "skills")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if len(key) < 32 {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	s := &Store{root: dir, key: append([]byte(nil), key...)}
	if err := s.ensureBuiltins(); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Store) ensureBuiltins() error {
	builtins := []Manifest{
		{Name: "file.upload", Kind: "source", DisplayName: "File Upload", Description: "上传文件并创建不可变 Resource", Version: "1.0.0", Risk: "low", SideEffect: "write", Permissions: []string{"resource.write"}, DataClasses: []string{"tenant-data"}, Health: "healthy", Builtin: true},
		{Name: "url.fetch", Kind: "source", DisplayName: "URL Fetch", Description: "通过受治理 HTTPS 链接创建 Resource", Version: "1.0.0", Risk: "medium", SideEffect: "external", Permissions: []string{"network.http", "resource.write"}, Health: "healthy", Builtin: true},
		{Name: "manual.form", Kind: "source", DisplayName: "Manual Form", Description: "收集结构化人工参数", Version: "1.0.0", Risk: "low", SideEffect: "read", Permissions: []string{}, Health: "healthy", Builtin: true},
		{Name: "http.request", Kind: "source", DisplayName: "HTTP Request", Description: "受域名和 SSRF 策略保护的 HTTP 请求", Version: "1.0.0", Risk: "medium", SideEffect: "external", Permissions: []string{"network.http"}, Health: "healthy", Builtin: true},
		{Name: "csv.read", Kind: "skill", DisplayName: "CSV Reader", Description: "读取 Resource 并校验结构化 CSV", Version: "1.0.0", Risk: "low", SideEffect: "read", Permissions: []string{"resource.read"}, Health: "healthy", Builtin: true},
		{Name: "sales.anomaly", Kind: "skill", DisplayName: "Sales Anomaly", Description: "计算门店销售额相对历史均值的异常", Version: "1.0.0", Risk: "low", SideEffect: "read", Permissions: []string{"resource.read"}, Health: "healthy", Builtin: true},
		{Name: "table.render", Kind: "renderer", DisplayName: "Table Renderer", Description: "将 Dataset 渲染为 Orbit 可筛选表格", Version: "1.0.0", Risk: "low", SideEffect: "write", Permissions: []string{"artifact.write"}, Health: "healthy", Builtin: true},
		{Name: "csv.write", Kind: "renderer", DisplayName: "CSV Writer", Description: "生成 CSV Artifact", Version: "1.0.0", Risk: "low", SideEffect: "write", Permissions: []string{"artifact.write"}, Health: "healthy", Builtin: true},
		{Name: "markdown.write", Kind: "renderer", DisplayName: "Markdown Writer", Description: "生成 Markdown Artifact", Version: "1.0.0", Risk: "low", SideEffect: "write", Permissions: []string{"artifact.write"}, Health: "healthy", Builtin: true},
		{Name: "artifact.store", Kind: "sink", DisplayName: "Artifact Store", Description: "将结果提交到租户 MinIO Artifact 空间", Version: "1.0.0", Risk: "low", SideEffect: "write", Permissions: []string{"artifact.write"}, Health: "healthy", Builtin: true},
		{Name: "webhook.send", Kind: "sink", DisplayName: "Webhook Delivery", Description: "带幂等键的受控 Webhook 投递", Version: "1.0.0", Risk: "high", SideEffect: "external", Permissions: []string{"network.http", "approval.required"}, Health: "healthy", Builtin: true},
	}
	for _, m := range builtins {
		m.Runtime = "orbit"
		m.Visibility = "tenant"
		m.TenantID = "*"
		m.ID = "skill_" + strings.ReplaceAll(m.Name, ".", "_")
		m.CreatedAt = time.Now().UTC()
		if err := s.saveManifest(m); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) List(tenantID, query string) ([]Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil {
		return s.listPostgres(tenantID, query)
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := []Manifest{}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		var m Manifest
		b, err := os.ReadFile(filepath.Join(s.root, e.Name()))
		if err != nil || json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.TenantID != "*" && m.TenantID != tenantID {
			continue
		}
		hay := strings.ToLower(m.Name + " " + m.DisplayName + " " + m.Description + " " + strings.Join(m.Permissions, " "))
		if q == "" || strings.Contains(hay, q) {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Health == out[j].Health {
			return out[i].Risk < out[j].Risk
		}
		return out[i].Health > out[j].Health
	})
	return out, nil
}
func (s *Store) Upsert(tenantID string, m Manifest) (*Manifest, error) {
	if strings.TrimSpace(m.Name) == "" {
		return nil, errors.New("skill name required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m.TenantID = tenantID
	if m.ID == "" {
		m.ID = "skill_" + random()
	}
	if m.Version == "" {
		m.Version = "0.1.0"
	}
	if m.Kind == "" {
		m.Kind = "skill"
	}
	if m.Runtime == "" {
		m.Runtime = "orbit"
	}
	if m.Visibility == "" {
		m.Visibility = "tenant"
	}
	if m.Health == "" {
		m.Health = "healthy"
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	if err := s.saveManifest(m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) saveManifest(m Manifest) error {
	if s.pool == nil {
		return write(filepath.Join(s.root, m.ID+".json"), m)
	}
	raw, _ := json.Marshal(m)
	tenant := m.TenantID
	if tenant == "*" {
		_, err := s.pool.Exec(context.Background(), `INSERT INTO plugin_manifests(tenant_id,id,name,kind,version,manifest,updated_at) VALUES($1,$2,$3,$4,$5,$6,now()) ON CONFLICT(tenant_id,id) DO UPDATE SET name=EXCLUDED.name,kind=EXCLUDED.kind,version=EXCLUDED.version,manifest=EXCLUDED.manifest,updated_at=now()`, tenant, m.ID, m.Name, m.Kind, m.Version, raw)
		return err
	}
	return s.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `INSERT INTO plugin_manifests(tenant_id,id,name,kind,version,manifest,updated_at) VALUES($1,$2,$3,$4,$5,$6,now()) ON CONFLICT(tenant_id,id) DO UPDATE SET name=EXCLUDED.name,kind=EXCLUDED.kind,version=EXCLUDED.version,manifest=EXCLUDED.manifest,updated_at=now()`, tenant, m.ID, m.Name, m.Kind, m.Version, raw)
		return err
	})
}

func (s *Store) listPostgres(tenant, query string) ([]Manifest, error) {
	var out []Manifest
	err := s.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(), `SELECT manifest FROM plugin_manifests WHERE tenant_id IN ('*',$1) ORDER BY name`, tenant)
		if err != nil {
			return err
		}
		defer rows.Close()
		q := strings.ToLower(strings.TrimSpace(query))
		for rows.Next() {
			var raw []byte
			var m Manifest
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			if json.Unmarshal(raw, &m) != nil {
				continue
			}
			hay := strings.ToLower(m.Name + " " + m.DisplayName + " " + m.Description + " " + strings.Join(m.Permissions, " "))
			if q == "" || strings.Contains(hay, q) {
				out = append(out, m)
			}
		}
		return rows.Err()
	})
	return out, err
}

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
func (s *Store) IssueCapability(c CapabilityClaims, args json.RawMessage) (string, error) {
	sum := sha256.Sum256(args)
	c.ArgumentHash = hex.EncodeToString(sum[:])
	if c.PolicyVersion == "" {
		c.PolicyVersion = "v1"
	}
	if c.ExpiresAt.IsZero() {
		c.ExpiresAt = time.Now().UTC().Add(5 * time.Minute)
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
func (s *Store) VerifyCapability(token string, args json.RawMessage) (*CapabilityClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("invalid capability")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid capability")
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, errors.New("invalid capability signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var c CapabilityClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, err
	}
	if time.Now().UTC().After(c.ExpiresAt) {
		return nil, errors.New("capability expired")
	}
	sum := sha256.Sum256(args)
	if c.ArgumentHash != hex.EncodeToString(sum[:]) {
		return nil, errors.New("capability argument mismatch")
	}
	return &c, nil
}
func write(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".skill-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o640); err != nil {
		tmp.Close()
		return err
	}
	if _, err = tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
func random() string { b := make([]byte, 8); _, _ = rand.Read(b); return hex.EncodeToString(b) }
