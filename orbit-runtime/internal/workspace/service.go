// Package workspace owns tenant-scoped logical workspaces and immutable
// resources. Blob bytes live in object storage; PostgreSQL owns identity,
// versions, schemas, mounts and lineage.
package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"orbit-runtime/internal/artifactstore"
)

type Workspace struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	Name         string    `json:"name"`
	Kind         string    `json:"kind"` // shared | department | agent
	OwnerAgentID string    `json:"owner_agent_id,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type Mount struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	WorkspaceID string    `json:"workspace_id"`
	AgentID     string    `json:"agent_id"`
	Access      string    `json:"access"` // read | write
	MountPath   string    `json:"mount_path"`
	CreatedAt   time.Time `json:"created_at"`
}

type Resource struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	WorkspaceID  string          `json:"workspace_id"`
	Kind         string          `json:"kind"` // file | dataset | link
	Name         string          `json:"name"`
	MediaType    string          `json:"media_type"`
	ObjectKey    string          `json:"-"`
	ExternalURL  string          `json:"external_url,omitempty"`
	SHA256       string          `json:"sha256,omitempty"`
	Size         int64           `json:"size"`
	Version      int             `json:"version"`
	SourcePlugin string          `json:"source_plugin"`
	Schema       json.RawMessage `json:"schema,omitempty"`
	CreatedBy    string          `json:"created_by,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

type RunWorkspace struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	RunID       string    `json:"run_id"`
	WorkspaceID string    `json:"workspace_id"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"created_at"`
}

type Service struct {
	pool *pgxpool.Pool
	blob artifactstore.Store
	mu   sync.Mutex
	ws   map[string]Workspace
	res  map[string]Resource
}

func New(ctx context.Context, databaseURL string, blob artifactstore.Store) (*Service, error) {
	if blob == nil {
		return nil, errors.New("workspace object store is required")
	}
	s := &Service{blob: blob, ws: map[string]Workspace{}, res: map[string]Resource{}}
	if strings.TrimSpace(databaseURL) == "" {
		return s, nil
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	s.pool = pool
	return s, nil
}

func (s *Service) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Service) tenantTx(ctx context.Context, tenantID string, fn func(pgx.Tx) error) error {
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

func (s *Service) EnsureDefault(ctx context.Context, tenantID string) (*Workspace, error) {
	items, err := s.ListWorkspaces(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == "workspace_default" {
			return &item, nil
		}
	}
	return s.CreateWorkspace(ctx, tenantID, Workspace{ID: "workspace_default", Name: "企业共享空间", Kind: "shared"})
}

func (s *Service) CreateWorkspace(ctx context.Context, tenantID string, value Workspace) (*Workspace, error) {
	value.Name = strings.TrimSpace(value.Name)
	if value.Name == "" {
		return nil, errors.New("workspace name required")
	}
	if value.Kind == "" {
		value.Kind = "shared"
	}
	if value.Kind != "shared" && value.Kind != "department" && value.Kind != "agent" {
		return nil, errors.New("invalid workspace kind")
	}
	if value.ID == "" {
		value.ID = newID("workspace")
	}
	value.TenantID, value.CreatedAt = tenantID, time.Now().UTC()
	if s.pool == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		key := tenantID + "/" + value.ID
		if _, ok := s.ws[key]; ok {
			return nil, errors.New("workspace exists")
		}
		s.ws[key] = value
		copy := value
		return &copy, nil
	}
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO workspaces(tenant_id,id,name,kind,owner_agent_id,created_at) VALUES($1,$2,$3,$4,$5,$6)`, tenantID, value.ID, value.Name, value.Kind, nilIfEmpty(value.OwnerAgentID), value.CreatedAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func (s *Service) ListWorkspaces(ctx context.Context, tenantID string) ([]Workspace, error) {
	if s.pool == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []Workspace{}
		for key, value := range s.ws {
			if strings.HasPrefix(key, tenantID+"/") {
				out = append(out, value)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
		return out, nil
	}
	out := []Workspace{}
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,name,kind,COALESCE(owner_agent_id,''),created_at FROM workspaces WHERE tenant_id=$1 ORDER BY created_at`, tenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v Workspace
			v.TenantID = tenantID
			if err := rows.Scan(&v.ID, &v.Name, &v.Kind, &v.OwnerAgentID, &v.CreatedAt); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) CreateMount(ctx context.Context, tenantID string, value Mount) (*Mount, error) {
	if value.WorkspaceID == "" || value.AgentID == "" {
		return nil, errors.New("workspace_id and agent_id required")
	}
	if value.Access != "read" && value.Access != "write" {
		return nil, errors.New("mount access must be read or write")
	}
	if value.MountPath == "" {
		value.MountPath = "/workspace"
	}
	value.ID = newID("mount")
	value.TenantID = tenantID
	value.CreatedAt = time.Now().UTC()
	if s.pool == nil {
		return &value, nil
	}
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO workspace_mounts(tenant_id,id,workspace_id,agent_id,access,mount_path,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, tenantID, value.ID, value.WorkspaceID, value.AgentID, value.Access, value.MountPath, value.CreatedAt)
		return e
	})
	return &value, err
}
func (s *Service) ListMounts(ctx context.Context, tenant, workspaceID string) ([]Mount, error) {
	if s.pool == nil {
		return []Mount{}, nil
	}
	var out []Mount
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT id,workspace_id,agent_id,access,mount_path,created_at FROM workspace_mounts WHERE tenant_id=$1 AND workspace_id=$2 ORDER BY created_at`, tenant, workspaceID)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v Mount
			v.TenantID = tenant
			if e := rows.Scan(&v.ID, &v.WorkspaceID, &v.AgentID, &v.Access, &v.MountPath, &v.CreatedAt); e != nil {
				return e
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) PutResource(ctx context.Context, tenantID, workspaceID, name, mediaType, sourcePlugin, createdBy string, data []byte) (*Resource, error) {
	if len(data) == 0 {
		return nil, errors.New("resource is empty")
	}
	if len(data) > 25<<20 {
		return nil, errors.New("resource exceeds 25 MiB")
	}
	if _, err := s.EnsureDefault(ctx, tenantID); err != nil {
		return nil, err
	}
	if workspaceID == "" {
		workspaceID = "workspace_default"
	}
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == "" {
		return nil, errors.New("resource name required")
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	if sourcePlugin == "" {
		sourcePlugin = "file.upload"
	}
	sum := sha256.Sum256(data)
	now := time.Now().UTC()
	id := newID("resource")
	objectKey := fmt.Sprintf("tenants/%s/resources/%s/v1/%s", tenantID, id, name)
	if err := s.blob.Put(ctx, objectKey, mediaType, data); err != nil {
		return nil, err
	}
	value := Resource{ID: id, TenantID: tenantID, WorkspaceID: workspaceID, Kind: "file", Name: name, MediaType: mediaType, ObjectKey: objectKey, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)), Version: 1, SourcePlugin: sourcePlugin, Schema: inferSchema(name, mediaType, data), CreatedBy: createdBy, CreatedAt: now}
	if len(value.Schema) > 0 {
		value.Kind = "dataset"
	}
	if s.pool == nil {
		s.mu.Lock()
		s.res[tenantID+"/"+id] = value
		s.mu.Unlock()
		copy := value
		return &copy, nil
	}
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO resources(tenant_id,id,workspace_id,kind,name,media_type,object_key,sha256,size,version,source_plugin,schema,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, tenantID, id, workspaceID, value.Kind, name, mediaType, objectKey, value.SHA256, value.Size, 1, sourcePlugin, nilIfNullJSON(value.Schema), nilIfEmpty(createdBy), now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func (s *Service) CreateLink(ctx context.Context, tenantID, workspaceID, name, rawURL, createdBy string) (*Resource, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("only absolute HTTPS resource links are accepted")
	}
	if workspaceID == "" {
		workspaceID = "workspace_default"
	}
	if _, err := s.EnsureDefault(ctx, tenantID); err != nil {
		return nil, err
	}
	value := Resource{ID: newID("resource"), TenantID: tenantID, WorkspaceID: workspaceID, Kind: "link", Name: strings.TrimSpace(name), MediaType: "text/uri-list", ExternalURL: u.String(), Version: 1, SourcePlugin: "url.fetch", CreatedBy: createdBy, CreatedAt: time.Now().UTC()}
	if value.Name == "" {
		value.Name = u.Host
	}
	if s.pool == nil {
		s.mu.Lock()
		s.res[tenantID+"/"+value.ID] = value
		s.mu.Unlock()
		return &value, nil
	}
	err = s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO resources(tenant_id,id,workspace_id,kind,name,media_type,external_url,size,version,source_plugin,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,0,1,$8,$9,$10)`, tenantID, value.ID, workspaceID, value.Kind, value.Name, value.MediaType, value.ExternalURL, value.SourcePlugin, nilIfEmpty(createdBy), value.CreatedAt)
		return err
	})
	return &value, err
}

func (s *Service) ListResources(ctx context.Context, tenantID, workspaceID string) ([]Resource, error) {
	if s.pool == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []Resource{}
		for key, value := range s.res {
			if strings.HasPrefix(key, tenantID+"/") && (workspaceID == "" || value.WorkspaceID == workspaceID) {
				out = append(out, value)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
		return out, nil
	}
	out := []Resource{}
	err := s.tenantTx(ctx, tenantID, func(tx pgx.Tx) error {
		query := `SELECT id,workspace_id,kind,name,media_type,COALESCE(object_key,''),COALESCE(external_url,''),COALESCE(sha256,''),size,version,source_plugin,COALESCE(schema,'null'::jsonb),COALESCE(created_by,''),created_at FROM resources WHERE tenant_id=$1`
		args := []any{tenantID}
		if workspaceID != "" {
			query += ` AND workspace_id=$2`
			args = append(args, workspaceID)
		}
		query += ` ORDER BY created_at DESC`
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v Resource
			v.TenantID = tenantID
			if err := rows.Scan(&v.ID, &v.WorkspaceID, &v.Kind, &v.Name, &v.MediaType, &v.ObjectKey, &v.ExternalURL, &v.SHA256, &v.Size, &v.Version, &v.SourcePlugin, &v.Schema, &v.CreatedBy, &v.CreatedAt); err != nil {
				return err
			}
			if bytes.Equal(v.Schema, []byte("null")) {
				v.Schema = nil
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) Resource(ctx context.Context, tenantID, id string) (*Resource, error) {
	items, err := s.ListResources(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, errors.New("resource not found")
}

func (s *Service) ReadResource(ctx context.Context, tenantID, id string) ([]byte, string, error) {
	value, err := s.Resource(ctx, tenantID, id)
	if err != nil {
		return nil, "", err
	}
	if value.Kind == "link" {
		return nil, "", errors.New("linked resource must be fetched through url.fetch policy broker")
	}
	reader, err := s.blob.Get(ctx, value.ObjectKey)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, (25<<20)+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > 25<<20 {
		return nil, "", errors.New("resource exceeds read limit")
	}
	sum := sha256.Sum256(data)
	if value.SHA256 != "" && hex.EncodeToString(sum[:]) != value.SHA256 {
		return nil, "", errors.New("resource checksum mismatch")
	}
	return data, value.MediaType, nil
}

func inferSchema(name, media string, data []byte) json.RawMessage {
	if !strings.HasSuffix(strings.ToLower(name), ".csv") && !strings.Contains(media, "csv") {
		return nil
	}
	reader := csv.NewReader(bytes.NewReader(data))
	header, err := reader.Read()
	if err != nil || len(header) == 0 {
		return nil
	}
	columns := make([]map[string]string, 0, len(header))
	for _, column := range header {
		columns = append(columns, map[string]string{"name": strings.TrimSpace(column), "type": "string"})
	}
	raw, _ := json.Marshal(map[string]any{"format": "csv", "columns": columns})
	return raw
}
func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
func nilIfEmpty(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
func nilIfNullJSON(value json.RawMessage) any {
	if len(value) == 0 {
		return nil
	}
	return value
}
