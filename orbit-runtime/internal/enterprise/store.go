package enterprise

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrTenantNotFound  = errors.New("tenant not found")
	ErrSessionNotFound = errors.New("session not found")
)

// Store is a local, atomically-written control-plane store. Its API always
// takes tenantID so callers cannot accidentally load a session globally.
// Production deployments can replace it with the same semantics backed by
// Postgres and row-level security.
type Store struct {
	root string
	mu   sync.Mutex
}

func NewStore(root string) (*Store, error) {
	s := &Store{root: root}
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o750); err != nil {
		return nil, fmt.Errorf("create enterprise data directory: %w", err)
	}
	if _, err := os.Stat(s.tenantsPath()); errors.Is(err, os.ErrNotExist) {
		now := time.Now().UTC()
		if err := s.writeJSONAtomic(s.tenantsPath(), []*Tenant{{
			ID: "tenant_demo", Name: "Northstar Demo", IsolationMode: "process", CreatedAt: now,
		}}); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) ListTenants() ([]*Tenant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadTenantsLocked()
}

func (s *Store) CreateTenant(req CreateTenantRequest) (*Tenant, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("tenant name is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tenants, err := s.loadTenantsLocked()
	if err != nil {
		return nil, err
	}
	t := &Tenant{ID: newID("tenant"), Name: name, IsolationMode: "process", CreatedAt: time.Now().UTC()}
	tenants = append(tenants, t)
	if err := s.writeJSONAtomic(s.tenantsPath(), tenants); err != nil {
		return nil, err
	}
	return clone(t), nil
}

func (s *Store) Tenant(id string) (*Tenant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tenantLocked(id)
}

func (s *Store) CreateSession(tenantID string, req CreateSessionRequest, defaultModel string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.tenantLocked(tenantID); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "New agent session"
	}
	workspaceID := strings.TrimSpace(req.WorkspaceID)
	if workspaceID == "" {
		workspaceID = "workspace_default"
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		agentID = "agent_default"
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = defaultModel
	}
	now := time.Now().UTC()
	session := &Session{
		ID: newID("session"), TenantID: tenantID, WorkspaceID: workspaceID, AgentID: agentID,
		Title: title, Model: model, State: SessionCreated, Events: make([]SessionEvent, 0),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.saveSessionLocked(session); err != nil {
		return nil, err
	}
	return clone(session), nil
}

func (s *Store) ListSessions(tenantID string) ([]*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.tenantLocked(tenantID); err != nil {
		return nil, err
	}
	dir := s.sessionDir(tenantID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return make([]*Session, 0), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]*Session, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		session, err := s.loadSessionPathLocked(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if session.TenantID != tenantID {
			return nil, fmt.Errorf("tenant isolation violation in %s", entry.Name())
		}
		out = append(out, session)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (s *Store) Session(tenantID, sessionID string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionLocked(tenantID, sessionID)
}

func (s *Store) UpdateSession(tenantID, sessionID string, fn func(*Session) error) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := s.sessionLocked(tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if err := fn(session); err != nil {
		return nil, err
	}
	session.UpdatedAt = time.Now().UTC()
	if err := s.saveSessionLocked(session); err != nil {
		return nil, err
	}
	return clone(session), nil
}

func (s *Store) AppendEvent(tenantID, sessionID string, event SessionEvent) error {
	_, err := s.UpdateSession(tenantID, sessionID, func(session *Session) error {
		event.Seq = int64(len(session.Events) + 1)
		event.RecordedAt = time.Now().UTC()
		event.Data = append(json.RawMessage(nil), event.Data...)
		session.Events = append(session.Events, event)
		return nil
	})
	return err
}

func (s *Store) tenantLocked(id string) (*Tenant, error) {
	if !safeID(id) {
		return nil, ErrTenantNotFound
	}
	tenants, err := s.loadTenantsLocked()
	if err != nil {
		return nil, err
	}
	for _, tenant := range tenants {
		if tenant.ID == id {
			return tenant, nil
		}
	}
	return nil, ErrTenantNotFound
}

func (s *Store) sessionLocked(tenantID, sessionID string) (*Session, error) {
	if !safeID(tenantID) || !safeID(sessionID) {
		return nil, ErrSessionNotFound
	}
	session, err := s.loadSessionPathLocked(filepath.Join(s.sessionDir(tenantID), sessionID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	if session.TenantID != tenantID {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

func (s *Store) loadTenantsLocked() ([]*Tenant, error) {
	var tenants []*Tenant
	if err := readJSON(s.tenantsPath(), &tenants); err != nil {
		return nil, err
	}
	if tenants == nil {
		tenants = make([]*Tenant, 0)
	}
	return tenants, nil
}

func (s *Store) loadSessionPathLocked(path string) (*Session, error) {
	var session Session
	if err := readJSON(path, &session); err != nil {
		return nil, err
	}
	if session.Events == nil {
		session.Events = make([]SessionEvent, 0)
	}
	return &session, nil
}

func (s *Store) saveSessionLocked(session *Session) error {
	dir := s.sessionDir(session.TenantID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	return s.writeJSONAtomic(filepath.Join(dir, session.ID+".json"), session)
}

func (s *Store) tenantsPath() string { return filepath.Join(s.root, "tenants.json") }
func (s *Store) sessionDir(tenantID string) string {
	return filepath.Join(s.root, "sessions", tenantID)
}

func readJSON(path string, target any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, target); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func (s *Store) writeJSONAtomic(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".orbit-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o640); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func safeID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func clone[T any](value *T) *T {
	b, _ := json.Marshal(value)
	var out T
	_ = json.Unmarshal(b, &out)
	return &out
}
