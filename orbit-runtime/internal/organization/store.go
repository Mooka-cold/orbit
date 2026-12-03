// Package organization provides tenant-scoped digital-organization records
// and structured agent collaboration. Context packages are explicit and
// minimal; private agent memory is never copied into collaboration messages.
package organization

import (
	"context"
	"crypto/rand"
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

var ErrNotFound = errors.New("organization: not found")

type Department struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}
type Position struct {
	ID                  string    `json:"id"`
	TenantID            string    `json:"tenant_id"`
	DepartmentID        string    `json:"department_id,omitempty"`
	Name                string    `json:"name"`
	Responsibilities    []string  `json:"responsibilities"`
	ReportsToPositionID string    `json:"reports_to_position_id,omitempty"`
	AllowedSkills       []string  `json:"allowed_skills"`
	MayDelegateTo       []string  `json:"may_delegate_to"`
	BudgetUSD           float64   `json:"budget_usd"`
	SLAMinutes          int       `json:"sla_minutes"`
	CreatedAt           time.Time `json:"created_at"`
}
type AgentProfile struct {
	ID              string    `json:"id"`
	TenantID        string    `json:"tenant_id"`
	Name            string    `json:"name"`
	PositionID      string    `json:"position_id"`
	Engine          string    `json:"engine"`
	FallbackEngines []string  `json:"fallback_engines,omitempty"`
	Model           string    `json:"model"`
	Status          string    `json:"status"`
	CurrentLoad     int       `json:"current_load"`
	SuccessRate     float64   `json:"success_rate"`
	Tags            []string  `json:"tags"`
	CreatedAt       time.Time `json:"created_at"`
}
type ContextPackage struct {
	Objective        string         `json:"objective"`
	AllowedArtifacts []string       `json:"allowed_artifacts"`
	Constraints      map[string]any `json:"constraints"`
	ExpectedOutput   string         `json:"expected_output"`
}
type Assignment struct {
	ID                 string         `json:"id"`
	TenantID           string         `json:"tenant_id"`
	WorkRunID          string         `json:"work_run_id"`
	ParentAssignmentID string         `json:"parent_assignment_id,omitempty"`
	FromAgentID        string         `json:"from_agent_id,omitempty"`
	AgentID            string         `json:"agent_id"`
	State              string         `json:"state"`
	Depth              int            `json:"depth"`
	Context            ContextPackage `json:"context"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}
type Message struct {
	ID              string    `json:"id"`
	Type            string    `json:"type"`
	SenderAgentID   string    `json:"sender_agent_id"`
	ReceiverAgentID string    `json:"receiver_agent_id,omitempty"`
	CorrelationID   string    `json:"correlation_id"`
	IdempotencyKey  string    `json:"idempotency_key"`
	Content         string    `json:"content"`
	ArtifactIDs     []string  `json:"artifact_ids,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}
type Thread struct {
	ID                  string    `json:"id"`
	TenantID            string    `json:"tenant_id"`
	WorkRunID           string    `json:"work_run_id"`
	Title               string    `json:"title"`
	ParticipantAgentIDs []string  `json:"participant_agent_ids"`
	Messages            []Message `json:"messages"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}
type tenantData struct {
	Departments []Department   `json:"departments"`
	Positions   []Position     `json:"positions"`
	Agents      []AgentProfile `json:"agents"`
	Assignments []Assignment   `json:"assignments"`
	Threads     []Thread       `json:"threads"`
}

type Store struct {
	root string
	pool *pgxpool.Pool
	mu   sync.Mutex
}

func NewStore(root string) (*Store, error) {
	dir := filepath.Join(root, "organizations")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Store{root: dir}, nil
}

func NewPostgresStore(ctx context.Context, databaseURL string) (*Store, error) {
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

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) Snapshot(tenantID string) (tenantData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(tenantID)
}
func (s *Store) ImportTenant(source *Store, tenantID string) (bool, error) {
	current, err := s.Snapshot(tenantID)
	if err != nil {
		return false, err
	}
	if len(current.Departments)+len(current.Positions)+len(current.Agents)+len(current.Assignments)+len(current.Threads) > 0 {
		return false, nil
	}
	legacy, err := source.Snapshot(tenantID)
	if err != nil {
		return false, err
	}
	if len(legacy.Departments)+len(legacy.Positions)+len(legacy.Agents)+len(legacy.Assignments)+len(legacy.Threads) == 0 {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return true, s.save(tenantID, legacy)
}
func (s *Store) CreateDepartment(tenantID, name string) (*Department, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("department name required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	v := Department{ID: id("dept"), TenantID: tenantID, Name: name, CreatedAt: time.Now().UTC()}
	d.Departments = append(d.Departments, v)
	if err := s.save(tenantID, d); err != nil {
		return nil, err
	}
	return &v, nil
}
func (s *Store) CreatePosition(tenantID string, p Position) (*Position, error) {
	if strings.TrimSpace(p.Name) == "" {
		return nil, errors.New("position name required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	p.ID = id("pos")
	p.TenantID = tenantID
	p.CreatedAt = time.Now().UTC()
	if p.BudgetUSD <= 0 {
		p.BudgetUSD = 5
	}
	if p.SLAMinutes <= 0 {
		p.SLAMinutes = 30
	}
	if p.Responsibilities == nil {
		p.Responsibilities = []string{}
	}
	if p.AllowedSkills == nil {
		p.AllowedSkills = []string{}
	}
	if p.MayDelegateTo == nil {
		p.MayDelegateTo = []string{}
	}
	d.Positions = append(d.Positions, p)
	if err := s.save(tenantID, d); err != nil {
		return nil, err
	}
	return &p, nil
}
func (s *Store) CreateAgent(tenantID string, a AgentProfile) (*AgentProfile, error) {
	if strings.TrimSpace(a.Name) == "" {
		return nil, errors.New("agent name required")
	}
	tags, err := normalizeTags(a.Tags)
	if err != nil {
		return nil, err
	}
	a.Tags = tags
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	if a.PositionID != "" {
		found := false
		for _, p := range d.Positions {
			if p.ID == a.PositionID {
				found = true
			}
		}
		if !found {
			return nil, errors.New("position not found")
		}
	}
	a.ID = id("agent")
	a.TenantID = tenantID
	if hasTag(a.Tags, "orbit_dev_agent") && a.Engine == "" {
		a.Engine = "codex"
		a.Model = "local Codex"
	} else if a.Engine == "" {
		a.Engine = "deepseek-harness"
		if hasTag(a.Tags, "orbit_test_agent") {
			a.Engine = "codex"
		}
	}
	if !validEngine(a.Engine) {
		return nil, errors.New("engine must be deepseek-harness, codex, or claude-code")
	}
	a.FallbackEngines = normalizeEngines(a.Engine, a.FallbackEngines)
	if a.Engine == "codex" && strings.TrimSpace(a.Model) == "" {
		a.Model = "tenant codex default"
	}
	if a.Status == "" {
		a.Status = "active"
	}
	a.CreatedAt = time.Now().UTC()
	d.Agents = append(d.Agents, a)
	if err := s.save(tenantID, d); err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) UpdateAgent(tenantID, agentID string, patch AgentProfile) (*AgentProfile, error) {
	tags, err := normalizeTags(patch.Tags)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	for i := range d.Agents {
		if d.Agents[i].ID != agentID {
			continue
		}
		if strings.TrimSpace(patch.Name) != "" {
			d.Agents[i].Name = strings.TrimSpace(patch.Name)
		}
		if patch.Tags != nil {
			d.Agents[i].Tags = tags
		}
		if patch.PositionID != "" {
			found := false
			for _, position := range d.Positions {
				if position.ID == patch.PositionID {
					found = true
					break
				}
			}
			if !found {
				return nil, errors.New("position not found")
			}
			d.Agents[i].PositionID = patch.PositionID
		}
		if patch.Engine != "" {
			if !validEngine(patch.Engine) {
				return nil, errors.New("engine must be deepseek-harness, codex, or claude-code")
			}
			d.Agents[i].Engine = patch.Engine
		}
		if patch.FallbackEngines != nil {
			d.Agents[i].FallbackEngines = normalizeEngines(d.Agents[i].Engine, patch.FallbackEngines)
		}
		if patch.Model != "" {
			d.Agents[i].Model = patch.Model
		}
		if patch.Status != "" {
			d.Agents[i].Status = patch.Status
		}
		if err := s.save(tenantID, d); err != nil {
			return nil, err
		}
		value := d.Agents[i]
		return &value, nil
	}
	return nil, ErrNotFound
}

func validEngine(engine string) bool {
	return engine == "deepseek-harness" || engine == "codex" || engine == "claude-code"
}

func normalizeEngines(primary string, values []string) []string {
	seen, output := map[string]bool{primary: true}, []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if validEngine(value) && !seen[value] {
			seen[value] = true
			output = append(output, value)
		}
	}
	return output
}

func normalizeTags(input []string) ([]string, error) {
	if len(input) > 20 {
		return nil, errors.New("an agent can have at most 20 tags")
	}
	seen, output := map[string]bool{}, []string{}
	for _, raw := range input {
		tag := strings.ToLower(strings.TrimSpace(raw))
		if tag == "" {
			continue
		}
		if len(tag) > 48 {
			return nil, errors.New("tag must be at most 48 characters")
		}
		for _, character := range tag {
			if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '_' || character == '-' || character == '.' || character == ':' {
				continue
			}
			return nil, errors.New("tags may contain lowercase letters, numbers, _, -, . and :")
		}
		if !seen[tag] {
			seen[tag] = true
			output = append(output, tag)
		}
	}
	sort.Strings(output)
	return output, nil
}

func hasTag(tags []string, target string) bool {
	for _, tag := range tags {
		if tag == target {
			return true
		}
	}
	return false
}
func (s *Store) FindAgents(tenantID, query string) ([]AgentProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	q := strings.ToLower(strings.TrimSpace(query))
	positions := map[string]Position{}
	for _, p := range d.Positions {
		positions[p.ID] = p
	}
	out := []AgentProfile{}
	for _, a := range d.Agents {
		p := positions[a.PositionID]
		hay := strings.ToLower(a.Name + " " + strings.Join(a.Tags, " ") + " " + p.Name + " " + strings.Join(p.Responsibilities, " ") + " " + strings.Join(p.AllowedSkills, " "))
		if q == "" || strings.Contains(hay, q) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CurrentLoad == out[j].CurrentLoad {
			return out[i].SuccessRate > out[j].SuccessRate
		}
		return out[i].CurrentLoad < out[j].CurrentLoad
	})
	return out, nil
}
func (s *Store) CreateAssignment(tenantID string, a Assignment) (*Assignment, error) {
	if a.AgentID == "" || a.WorkRunID == "" {
		return nil, errors.New("agent_id and work_run_id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	agentOK := false
	for _, agent := range d.Agents {
		if agent.ID == a.AgentID {
			agentOK = true
		}
	}
	if !agentOK {
		return nil, errors.New("agent not found")
	}
	if a.ParentAssignmentID != "" {
		found := false
		for _, parent := range d.Assignments {
			if parent.ID == a.ParentAssignmentID {
				found = true
				a.Depth = parent.Depth + 1
			}
		}
		if !found {
			return nil, errors.New("parent assignment not found")
		}
	}
	if a.Depth > 3 {
		return nil, errors.New("maximum delegation depth is 3")
	}
	active := 0
	for _, existing := range d.Assignments {
		if existing.WorkRunID == a.WorkRunID && existing.State != "completed" && existing.State != "rejected" {
			active++
		}
	}
	if active >= 8 {
		return nil, errors.New("maximum 8 participating agents per run")
	}
	a.ID = id("assignment")
	a.TenantID = tenantID
	if a.State == "" {
		a.State = "offered"
	}
	now := time.Now().UTC()
	a.CreatedAt = now
	a.UpdatedAt = now
	d.Assignments = append(d.Assignments, a)
	if err := s.save(tenantID, d); err != nil {
		return nil, err
	}
	return &a, nil
}
func (s *Store) UpdateAssignment(tenantID, idValue, state string) (*Assignment, error) {
	allowed := map[string]bool{"accepted": true, "rejected": true, "clarification_requested": true, "in_progress": true, "blocked": true, "completed": true}
	if !allowed[state] {
		return nil, errors.New("invalid assignment state")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	for i := range d.Assignments {
		if d.Assignments[i].ID == idValue {
			d.Assignments[i].State = state
			d.Assignments[i].UpdatedAt = time.Now().UTC()
			if err := s.save(tenantID, d); err != nil {
				return nil, err
			}
			v := d.Assignments[i]
			return &v, nil
		}
	}
	return nil, ErrNotFound
}
func (s *Store) CreateThread(tenantID string, t Thread) (*Thread, error) {
	if t.WorkRunID == "" {
		return nil, errors.New("work_run_id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	t.ID = id("thread")
	t.TenantID = tenantID
	if t.Title == "" {
		t.Title = "Agent collaboration"
	}
	t.Messages = []Message{}
	now := time.Now().UTC()
	t.CreatedAt = now
	t.UpdatedAt = now
	d.Threads = append(d.Threads, t)
	if err := s.save(tenantID, d); err != nil {
		return nil, err
	}
	return &t, nil
}
func (s *Store) AppendMessage(tenantID, threadID string, m Message) (*Message, error) {
	valid := map[string]bool{"task.offered": true, "task.accepted": true, "task.rejected": true, "delegation.requested": true, "delegation.accepted": true, "progress.updated": true, "artifact.created": true, "decision.proposed": true, "approval.requested": true, "blocker.reported": true, "handoff.completed": true, "task.completed": true}
	if !valid[m.Type] {
		return nil, errors.New("invalid structured message type")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, _ := s.load(tenantID)
	for i := range d.Threads {
		if d.Threads[i].ID != threadID {
			continue
		}
		for _, existing := range d.Threads[i].Messages {
			if m.IdempotencyKey != "" && existing.IdempotencyKey == m.IdempotencyKey {
				v := existing
				return &v, nil
			}
		}
		m.ID = id("msg")
		if m.CorrelationID == "" {
			m.CorrelationID = threadID
		}
		m.CreatedAt = time.Now().UTC()
		d.Threads[i].Messages = append(d.Threads[i].Messages, m)
		d.Threads[i].UpdatedAt = m.CreatedAt
		if err := s.save(tenantID, d); err != nil {
			return nil, err
		}
		return &m, nil
	}
	return nil, ErrNotFound
}

func (s *Store) load(tenantID string) (tenantData, error) {
	var d tenantData
	if s.pool != nil {
		var raw []byte
		err := s.tenantTx(context.Background(), tenantID, func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `SELECT data FROM organization_snapshots WHERE tenant_id=$1`, tenantID).Scan(&raw)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return emptyData(), nil
		}
		if err != nil {
			return d, err
		}
		return d, json.Unmarshal(raw, &d)
	}
	b, err := os.ReadFile(s.path(tenantID))
	if errors.Is(err, os.ErrNotExist) {
		return emptyData(), nil
	}
	if err != nil {
		return d, err
	}
	err = json.Unmarshal(b, &d)
	return d, err
}
func (s *Store) save(tenantID string, d tenantData) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	if s.pool != nil {
		return s.tenantTx(context.Background(), tenantID, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), `INSERT INTO organization_snapshots(tenant_id,data,updated_at) VALUES($1,$2,now()) ON CONFLICT(tenant_id) DO UPDATE SET data=EXCLUDED.data,updated_at=now()`, tenantID, b)
			return err
		})
	}
	tmp, err := os.CreateTemp(s.root, ".org-*.tmp")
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
	return os.Rename(name, s.path(tenantID))
}
func emptyData() tenantData {
	return tenantData{Departments: []Department{}, Positions: []Position{}, Agents: []AgentProfile{}, Assignments: []Assignment{}, Threads: []Thread{}}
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
func (s *Store) path(t string) string { return filepath.Join(s.root, t+".json") }
func id(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
