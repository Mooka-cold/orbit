package work

import (
	"crypto/rand"
	"crypto/sha256"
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

var ErrNotFound = errors.New("work: not found")

type Store struct {
	root string
	mu   sync.Mutex
}

func NewStore(root string) (*Store, error) {
	s := &Store{root: root}
	for _, dir := range []string{"works", "runs", "approvals", "artifacts", "step-commits", "run-checkpoints", "receipts"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
			return nil, err
		}
	}
	return s, nil
}
func (s *Store) Receipt(tenant, provider, key string) (*SideEffectReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var value SideEffectReceipt
	if readJSON(filepath.Join(s.root, "receipts", tenant, provider+"-"+key+".json"), &value) != nil {
		return nil, ErrNotFound
	}
	return &value, nil
}
func (s *Store) SaveReceipt(value *SideEffectReceipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.root, "receipts", value.TenantID, value.Provider+"-"+value.IdempotencyKey+".json"), value)
}

func (s *Store) SaveStepCommit(value *StepCommit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.root, "step-commits", value.TenantID, value.ID+".json"), value)
}
func (s *Store) SaveCheckpoint(value *RunCheckpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.root, "run-checkpoints", value.TenantID, value.ID+".json"), value)
}
func (s *Store) ListCheckpoints(tenantID, runID string) ([]RunCheckpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.root, "run-checkpoints", tenantID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []RunCheckpoint{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []RunCheckpoint{}
	for _, entry := range entries {
		var value RunCheckpoint
		if readJSON(filepath.Join(dir, entry.Name()), &value) == nil && value.RunID == runID {
			out = append(out, value)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) CreateDraft(tenantID string, req CreateDraftRequest) (*Work, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, errors.New("work prompt is required")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = deriveName(prompt)
	}
	owner := strings.TrimSpace(req.OwnerAgentID)
	if owner == "" {
		owner = "agent_ops"
	}
	now := time.Now().UTC()
	inputs, outputs := defaultPorts()
	w := &Work{ID: newID("work"), TenantID: tenantID, Name: name, Objective: prompt, Prompt: prompt, OwnerAgentID: owner, Status: StatusDraft, BudgetUSD: 5, DeadlineMinutes: 30, Steps: defaultSteps(), InputPorts: inputs, OutputPorts: outputs, Triggers: []Trigger{{ID: newID("trigger"), Type: "manual", Enabled: true, CreatedAt: now}}, CreatedAt: now, UpdatedAt: now}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.saveWork(w); err != nil {
		return nil, err
	}
	return cloneWork(w), nil
}

func defaultSteps() []StepDefinition {
	return []StepDefinition{
		{ID: "load_sales", Name: "读取销售数据", Kind: StepSkill, Skill: "csv.read", Instructions: "读取并校验销售 CSV"},
		{ID: "analyze", Name: "识别经营异常", Kind: StepAgent, Skill: "sales.anomaly", Instructions: "比较昨日销售额与历史均值，保留证据"},
		{ID: "report", Name: "生成经营日报", Kind: StepSkill, Skill: "csv.write", Instructions: "生成 Markdown 和 CSV 报告"},
		{ID: "approve", Name: "负责人审批", Kind: StepApproval, Instructions: "确认报告后才允许对外投递"},
		{ID: "deliver", Name: "投递结果", Kind: StepDelivery, Skill: "webhook.send", Instructions: "通过签名 Webhook 投递"},
	}
}

func defaultPorts() ([]PortDefinition, []PortDefinition) {
	inputSchema, _ := json.Marshal(map[string]any{"type": "object", "required": []string{"date", "store", "sales"}})
	return []PortDefinition{
			{ID: "sales_data", Name: "销售明细", Kind: "dataset", Required: true, MediaTypes: []string{"text/csv", "application/vnd.ms-excel"}, Schema: inputSchema, Plugin: "file.upload"},
			{ID: "threshold", Name: "异常阈值", Kind: "parameter", Required: true, Plugin: "manual.form"},
		}, []PortDefinition{
			{ID: "anomaly_table", Name: "异常数据表", Kind: "artifact", Required: true, MediaTypes: []string{"application/vnd.orbit.dataset+json"}, Plugin: "table.render"},
			{ID: "daily_report", Name: "经营日报", Kind: "artifact", Required: true, MediaTypes: []string{"text/markdown", "text/csv"}, Plugin: "artifact.store"},
		}
}

func (s *Store) ListWorks(tenantID string) ([]*Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.root, "works", tenantID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []*Work{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []*Work{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" || strings.Contains(e.Name(), ".v") {
			continue
		}
		w, err := s.loadWorkPath(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if w.TenantID == tenantID {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (s *Store) Work(tenantID, id string) (*Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.loadWorkPath(s.workPath(tenantID, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil || w.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return w, nil
}

func (s *Store) Version(tenantID, workID string, version int) (*Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var value Version
	if err := readJSON(s.versionPath(tenantID, workID, version), &value); err != nil || value.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return &value, nil
}

func (s *Store) Update(tenantID, id string, req UpdateRequest) (*Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.loadWorkPath(s.workPath(tenantID, id))
	if err != nil || w.TenantID != tenantID {
		return nil, ErrNotFound
	}
	if w.Status != StatusDraft {
		return nil, errors.New("only draft work can be edited")
	}
	if req.Name != nil {
		w.Name = strings.TrimSpace(*req.Name)
	}
	if req.Objective != nil {
		w.Objective = strings.TrimSpace(*req.Objective)
	}
	if req.OwnerAgentID != nil {
		w.OwnerAgentID = strings.TrimSpace(*req.OwnerAgentID)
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
		return nil, errors.New("name and at least one step are required")
	}
	w.UpdatedAt = time.Now().UTC()
	if err := s.saveWork(w); err != nil {
		return nil, err
	}
	return cloneWork(w), nil
}

func (s *Store) Publish(tenantID, id string) (*Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.loadWorkPath(s.workPath(tenantID, id))
	if err != nil || w.TenantID != tenantID {
		return nil, ErrNotFound
	}
	if w.Status != StatusDraft {
		return nil, errors.New("only a draft can be published")
	}
	w.CurrentVersion++
	w.Status = StatusPublished
	now := time.Now().UTC()
	w.UpdatedAt = now
	v := Version{TenantID: tenantID, WorkID: w.ID, Version: w.CurrentVersion, Name: w.Name, Objective: w.Objective, OwnerAgentID: w.OwnerAgentID, BudgetUSD: w.BudgetUSD, DeadlineMinutes: w.DeadlineMinutes, Steps: w.Steps, InputPorts: w.InputPorts, OutputPorts: w.OutputPorts, PublishedAt: now}
	if err := writeAtomic(s.versionPath(tenantID, id, v.Version), v); err != nil {
		return nil, err
	}
	if err := s.saveWork(w); err != nil {
		return nil, err
	}
	return cloneWork(w), nil
}

func (s *Store) CreateRun(tenantID, workID string, req StartRunRequest) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.loadWorkPath(s.workPath(tenantID, workID))
	if err != nil || w.TenantID != tenantID {
		return nil, ErrNotFound
	}
	if w.Status != StatusPublished {
		return nil, errors.New("work must be published")
	}
	if req.IdempotencyKey != "" {
		if existing := s.findRunByKey(tenantID, workID, req.IdempotencyKey); existing != nil {
			return existing, nil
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
	for _, d := range w.Steps {
		r.Steps = append(r.Steps, StepRun{ID: newID("step"), DefinitionID: d.ID, Name: d.Name, Kind: d.Kind, Skill: d.Skill, AgentID: d.AgentID, Role: d.Role, State: "pending"})
	}
	if err := s.saveRun(r); err != nil {
		return nil, err
	}
	return cloneRun(r), nil
}

func (s *Store) Run(tenantID, id string) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.loadRunPath(s.runPath(tenantID, id))
	if err != nil || r.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return r, nil
}
func (s *Store) ListRuns(tenantID, workID string) ([]*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.root, "runs", tenantID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []*Run{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []*Run{}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		r, err := s.loadRunPath(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if r.TenantID == tenantID && (workID == "" || r.WorkID == workID) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) ListRunnableRuns() ([]*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := filepath.Join(s.root, "runs")
	tenants, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []*Run
	for _, tenant := range tenants {
		if !tenant.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, tenant.Name()))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			r, err := s.loadRunPath(filepath.Join(root, tenant.Name(), entry.Name()))
			if err != nil {
				return nil, err
			}
			if r.State == RunQueued || r.State == RunRunning {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func (s *Store) CreateTrigger(tenantID, workID string, req CreateTriggerRequest) (*Trigger, string, error) {
	if req.Type != "webhook" && req.Type != "cron" {
		return nil, "", errors.New("trigger type must be webhook or cron")
	}
	if req.Type == "cron" && !cronValid(req.Cron) {
		return nil, "", errors.New("cron must contain five fields using *, */n, or integers")
	}
	secret := ""
	if req.Type == "webhook" {
		secret = newID("whsec")
		sum := sha256.Sum256([]byte(secret))
		req.Cron = hex.EncodeToString(sum[:])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.loadWorkPath(s.workPath(tenantID, workID))
	if err != nil || w.TenantID != tenantID {
		return nil, "", ErrNotFound
	}
	trigger := Trigger{ID: newID("trigger"), Type: req.Type, Cron: req.Cron, Input: req.Input, InputBindings: req.InputBindings, OutputBindings: req.OutputBindings, Enabled: true, CreatedAt: time.Now().UTC()}
	if req.Type == "webhook" {
		trigger.SecretHash = req.Cron
		trigger.Cron = ""
		trigger.SecretHint = secret[len(secret)-6:]
	}
	w.Triggers = append(w.Triggers, trigger)
	w.UpdatedAt = time.Now().UTC()
	if err := s.saveWork(w); err != nil {
		return nil, "", err
	}
	return &trigger, secret, nil
}

func (s *Store) ResolveWebhook(triggerID string) (*WebhookRoute, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := filepath.Join(s.root, "works")
	tenants, _ := os.ReadDir(root)
	for _, tenant := range tenants {
		if !tenant.IsDir() {
			continue
		}
		entries, _ := os.ReadDir(filepath.Join(root, tenant.Name()))
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" || strings.Contains(entry.Name(), ".v") {
				continue
			}
			w, err := s.loadWorkPath(filepath.Join(root, tenant.Name(), entry.Name()))
			if err != nil {
				continue
			}
			for _, trigger := range w.Triggers {
				if trigger.ID == triggerID && trigger.Type == "webhook" && trigger.Enabled {
					return &WebhookRoute{TenantID: w.TenantID, WorkID: w.ID, TriggerID: trigger.ID, KeyHash: trigger.SecretHash}, nil
				}
			}
		}
	}
	return nil, ErrNotFound
}
func (s *Store) UpdateRun(tenantID, id string, fn func(*Run) error) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.loadRunPath(s.runPath(tenantID, id))
	if err != nil || r.TenantID != tenantID {
		return nil, ErrNotFound
	}
	if err := fn(r); err != nil {
		return nil, err
	}
	r.UpdatedAt = time.Now().UTC()
	if err := s.saveRun(r); err != nil {
		return nil, err
	}
	return cloneRun(r), nil
}

func (s *Store) SaveApproval(a *Approval) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(s.approvalPath(a.TenantID, a.ID), a)
}
func (s *Store) Approval(tenantID, id string) (*Approval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var a Approval
	if err := readJSON(s.approvalPath(tenantID, id), &a); err != nil || a.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return &a, nil
}
func (s *Store) DecideApproval(tenantID, id, decision, note string) (*Approval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var a Approval
	if err := readJSON(s.approvalPath(tenantID, id), &a); err != nil || a.TenantID != tenantID {
		return nil, ErrNotFound
	}
	if a.State != "pending" {
		return nil, errors.New("approval is already decided")
	}
	if decision != "approved" && decision != "rejected" {
		return nil, errors.New("decision must be approved or rejected")
	}
	now := time.Now().UTC()
	a.State = decision
	a.DecisionNote = note
	a.DecidedAt = &now
	if err := writeAtomic(s.approvalPath(tenantID, id), a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) findRunByKey(tenantID, workID, key string) *Run {
	dir := filepath.Join(s.root, "runs", tenantID)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		var r Run
		if readJSON(filepath.Join(dir, e.Name()), &r) == nil && r.WorkID == workID && r.IdempotencyKey == key {
			return &r
		}
	}
	return nil
}
func (s *Store) saveWork(w *Work) error { return writeAtomic(s.workPath(w.TenantID, w.ID), w) }
func (s *Store) saveRun(r *Run) error   { return writeAtomic(s.runPath(r.TenantID, r.ID), r) }
func (s *Store) loadWorkPath(p string) (*Work, error) {
	var w Work
	if err := readJSON(p, &w); err != nil {
		return nil, err
	}
	return &w, nil
}
func (s *Store) loadRunPath(p string) (*Run, error) {
	var r Run
	if err := readJSON(p, &r); err != nil {
		return nil, err
	}
	extractBindings(&r)
	return &r, nil
}
func (s *Store) workPath(t, id string) string { return filepath.Join(s.root, "works", t, id+".json") }
func (s *Store) versionPath(t, id string, v int) string {
	return filepath.Join(s.root, "works", t, fmt.Sprintf("%s.v%d.json", id, v))
}
func (s *Store) runPath(t, id string) string { return filepath.Join(s.root, "runs", t, id+".json") }
func (s *Store) approvalPath(t, id string) string {
	return filepath.Join(s.root, "approvals", t, id+".json")
}

func writeAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".orbit-*.tmp")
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
func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
func deriveName(prompt string) string {
	r := []rune(strings.TrimSpace(prompt))
	if len(r) > 24 {
		r = r[:24]
	}
	return string(r)
}
func cloneWork(w *Work) *Work {
	b, _ := json.Marshal(w)
	var c Work
	_ = json.Unmarshal(b, &c)
	return &c
}
func cloneRun(r *Run) *Run { b, _ := json.Marshal(r); var c Run; _ = json.Unmarshal(b, &c); return &c }
