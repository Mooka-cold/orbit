package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit-runtime/internal/artifactstore"
)

type Manager struct {
	store      Repository
	client     *http.Client
	mu         sync.Mutex
	running    map[string]context.CancelFunc
	fences     map[string]int64
	workerID   string
	artifacts  artifactstore.Store
	resources  ResourceReader
	agent      AgentExecutor
	governance ExecutionGovernance
}

type ResourceReader interface {
	ReadResource(context.Context, string, string) ([]byte, string, error)
}
type ExecutionGovernance interface {
	BeforeStep(context.Context, *Run, StepDefinition) error
	AfterStep(context.Context, *Run, StepDefinition, json.RawMessage) error
}

func NewManager(store Repository, artifactRoots ...string) *Manager {
	root := "./.orbit-artifacts"
	if local, ok := store.(*Store); ok {
		root = filepath.Join(local.root, "artifacts")
	}
	if len(artifactRoots) > 0 && artifactRoots[0] != "" {
		root = artifactRoots[0]
	}
	return &Manager{store: store, artifacts: &artifactstore.Local{Root: root}, client: &http.Client{Timeout: 10 * time.Second}, running: map[string]context.CancelFunc{}, fences: map[string]int64{}, workerID: newID("worker")}
}

func (m *Manager) UseArtifactStore(store artifactstore.Store) {
	if store != nil {
		m.artifacts = store
	}
}

func (m *Manager) UseResourceReader(reader ResourceReader)      { m.resources = reader }
func (m *Manager) UseAgentExecutor(executor AgentExecutor)      { m.agent = executor }
func (m *Manager) UseGovernance(governance ExecutionGovernance) { m.governance = governance }

func (m *Manager) Start(ctx context.Context) {
	m.dispatchQueued(ctx)
	m.dispatchCron(ctx)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.dispatchQueued(ctx)
				m.dispatchCron(ctx)
			}
		}
	}()
}

func (m *Manager) dispatchCron(ctx context.Context) {
	scheduler, ok := m.store.(CronRepository)
	if !ok {
		return
	}
	fires, err := scheduler.ClaimDueCron(ctx, time.Now().UTC())
	if err != nil {
		return
	}
	for _, fire := range fires {
		key := "cron:" + fire.TriggerID + ":" + fire.ScheduledAt.UTC().Format("200601021504")
		_, _ = m.store.CreateRun(fire.TenantID, fire.WorkID, StartRunRequest{Input: fire.Input, InputBindings: fire.InputBindings, OutputBindings: fire.OutputBindings, TriggerType: "cron", IdempotencyKey: key})
	}
}

func (m *Manager) dispatchQueued(ctx context.Context) {
	if leased, ok := m.store.(LeaseRepository); ok {
		for {
			run, fence, err := leased.ClaimNext(ctx, m.workerID, 15*time.Second)
			if err != nil || run == nil {
				return
			}
			m.mu.Lock()
			m.fences[run.ID] = fence
			m.mu.Unlock()
			go m.Execute(ctx, run.TenantID, run.ID)
		}
	}
	runs, _ := m.store.ListRunnableRuns()
	for _, run := range runs {
		go m.Execute(ctx, run.TenantID, run.ID)
	}
}

func (m *Manager) Execute(parent context.Context, tenantID, runID string) {
	m.mu.Lock()
	if _, ok := m.running[runID]; ok {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	m.running[runID] = cancel
	m.mu.Unlock()
	defer func() { cancel(); m.mu.Lock(); delete(m.running, runID); delete(m.fences, runID); m.mu.Unlock() }()
	if leased, ok := m.store.(LeaseRepository); ok {
		m.mu.Lock()
		fence := m.fences[runID]
		m.mu.Unlock()
		if fence > 0 {
			go m.heartbeat(ctx, leased, tenantID, runID, fence)
		}
	}
	if _, err := m.update(tenantID, runID, func(r *Run) error {
		if r.State != RunQueued && r.State != RunRunning {
			return errors.New("run is not executable")
		}
		r.State = RunRunning
		r.Error = ""
		return nil
	}); err != nil {
		return
	}
	for {
		r, err := m.store.Run(tenantID, runID)
		if err != nil || r.State != RunRunning {
			return
		}
		idx := -1
		for i := range r.Steps {
			if r.Steps[i].State == "pending" || r.Steps[i].State == "running" {
				idx = i
				break
			}
		}
		if idx < 0 {
			now := time.Now().UTC()
			_, _ = m.update(tenantID, runID, func(cur *Run) error { cur.State = RunCompleted; cur.FinishedAt = &now; return nil })
			return
		}
		if r.Steps[idx].State == "running" && r.Steps[idx].Role != "" {
			restored, err := m.restoreCommittedStage(r, idx)
			if err != nil {
				return
			}
			if restored {
				continue
			}
		}
		definition, err := m.definition(r, r.Steps[idx].DefinitionID)
		if err != nil {
			m.fail(tenantID, runID, idx, err)
			return
		}
		if m.governance != nil {
			if err := m.governance.BeforeStep(ctx, r, definition); err != nil {
				m.fail(tenantID, runID, idx, err)
				return
			}
		}
		now := time.Now().UTC()
		if definition.Kind == StepApproval || definition.Kind == StepDelivery {
			if err := m.checkpoint(r, &r.Steps[idx], "safe_boundary", "before "+string(definition.Kind), true, nil); err != nil {
				m.fail(tenantID, runID, idx, err)
				return
			}
		}
		r, err = m.update(tenantID, runID, func(cur *Run) error {
			if cur.State != RunRunning {
				return errors.New("run is no longer running")
			}
			cur.Steps[idx].State = "running"
			cur.Steps[idx].StartedAt = &now
			cur.Steps[idx].Attempt++
			cur.Steps[idx].AgentID = definition.AgentID
			if cur.Steps[idx].AgentID == "" {
				cur.Steps[idx].AgentID = cur.OwnerAgentID
			}
			cur.Steps[idx].Role = definition.Role
			if definition.Kind == StepAgent {
				request := agentRequest(cur, definition, idx)
				cur.Steps[idx].Input, _ = json.Marshal(request)
			}
			return nil
		})
		if err != nil {
			return
		}
		executionCtx, release, contextErr := m.repairStepContext(ctx, r)
		if contextErr != nil {
			m.fail(tenantID, runID, idx, contextErr)
			return
		}
		output, artifacts, approval, err := m.executeStep(executionCtx, r, definition, idx)
		release()
		// Preserve partial native evidence even when a runtime fails or is interrupted.
		persisted, persistErr := m.update(tenantID, runID, func(cur *Run) error {
			cur.DSHSessionID, cur.RuntimeGeneration = r.DSHSessionID, r.RuntimeGeneration
			cur.Steps[idx].SessionID, cur.Steps[idx].Engine = r.Steps[idx].SessionID, r.Steps[idx].Engine
			cur.Steps[idx].Output = output
			cur.Artifacts = append(cur.Artifacts, artifacts...)
			return nil
		})
		if persistErr != nil {
			return
		}
		r = persisted
		if ctx.Err() != nil && err == nil {
			err = ctx.Err()
		}
		if err == nil && m.governance != nil {
			err = m.governance.AfterStep(ctx, r, definition, output)
		}
		if err != nil {
			if ctx.Err() == nil {
				repaired, repairErr := m.scheduleRepair(r, idx, err)
				if repaired {
					continue
				}
				if repairErr != nil {
					err = fmt.Errorf("%w; repair stopped: %v", err, repairErr)
				}
			}
			m.fail(tenantID, runID, idx, err)
			return
		}
		if err := m.commitStep(r, &r.Steps[idx], output, artifacts); err != nil {
			m.fail(tenantID, runID, idx, fmt.Errorf("persist step evidence: %w", err))
			return
		}
		if definition.Kind == StepAgent && definition.Role != "" {
			if err := m.checkpoint(r, &r.Steps[idx], "stage_completed", definition.Role+" stage evidence committed", true, output); err != nil {
				m.fail(tenantID, runID, idx, err)
				return
			}
		}
		finished := time.Now().UTC()
		if _, err := m.update(tenantID, runID, func(cur *Run) error {
			if cur.State != RunRunning {
				return errors.New("run is no longer running")
			}
			cur.Steps[idx].State = "completed"
			cur.Steps[idx].Error = ""
			cur.Steps[idx].Output = output
			cur.Steps[idx].FinishedAt = &finished
			if approval != nil {
				cur.State = RunAwaitingApproval
				cur.ApprovalID = approval.ID
			}
			return nil
		}); err != nil {
			return
		}
		if definition.Kind == StepDelivery {
			var deliveryResult struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(output, &deliveryResult) == nil && deliveryResult.Status == "delivered" {
				if err := m.checkpoint(r, &r.Steps[idx], "side_effect_receipt", "delivery completed", true, output); err != nil {
					m.fail(tenantID, runID, idx, err)
					return
				}
			}
		}
		if approval != nil {
			return
		}
	}
}

func (m *Manager) update(tenantID, runID string, fn func(*Run) error) (*Run, error) {
	if leased, ok := m.store.(LeaseRepository); ok {
		m.mu.Lock()
		fence := m.fences[runID]
		m.mu.Unlock()
		if fence > 0 {
			return leased.UpdateRunFenced(tenantID, runID, fence, fn)
		}
	}
	return m.store.UpdateRun(tenantID, runID, fn)
}

func (m *Manager) heartbeat(ctx context.Context, store LeaseRepository, tenantID, runID string, fence int64) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := store.Heartbeat(ctx, tenantID, runID, fence, 15*time.Second); err != nil {
				m.mu.Lock()
				if cancel := m.running[runID]; cancel != nil {
					cancel()
				}
				m.mu.Unlock()
				return
			}
		}
	}
}

func (m *Manager) Cancel(tenantID, runID string) (*Run, error) {
	r, err := m.store.UpdateRun(tenantID, runID, func(r *Run) error {
		if r.State == RunCompleted || r.State == RunCancelled {
			return errors.New("run is terminal")
		}
		r.State = RunCancelled
		now := time.Now().UTC()
		r.FinishedAt = &now
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	cancel := m.running[runID]
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	payload, _ := json.Marshal(map[string]any{"steps": r.Steps, "artifacts": r.Artifacts, "run_state": r.State})
	safe := true
	for _, step := range r.Steps {
		if step.State == "running" {
			safe = false
		}
	}
	if err := m.checkpoint(r, nil, "cancelled", "run cancelled; inspect workspace evidence before resuming", safe, payload); err != nil {
		return r, err
	}
	return r, nil
}

func (m *Manager) Retry(_ context.Context, tenantID, runID string) (*Run, error) {
	m.mu.Lock()
	_, stillExecuting := m.running[runID]
	m.mu.Unlock()
	if stillExecuting {
		return nil, errors.New("the previous execution is still settling; retry after its evidence has been saved")
	}
	existing, err := m.store.Run(tenantID, runID)
	if err != nil {
		return nil, err
	}
	var setup struct {
		Schema   string `json:"delivery_schema"`
		Prepared bool   `json:"delivery_prepared"`
	}
	if err := json.Unmarshal(existing.Input, &setup); err != nil {
		return nil, err
	}
	if setup.Schema == "orbit.delivery/v1" {
		if !setup.Prepared {
			return nil, errors.New("delivery preparation did not finish; start a new delivery to save its context and audit snapshot")
		}
		if existing.State == RunCancelled {
			return nil, errors.New("cancelled team deliveries cannot resume automatically; start a new reviewed delivery")
		}
	}
	if existing.ApprovalID != "" {
		approval, err := m.store.Approval(tenantID, existing.ApprovalID)
		if err != nil {
			return nil, err
		}
		if approval.State != "approved" {
			return nil, errors.New("an unapproved or rejected human decision cannot be bypassed by retry; start a new reviewed run")
		}
	}
	r, err := m.store.UpdateRun(tenantID, runID, func(r *Run) error {
		if r.State != RunFailed && r.State != RunCancelled {
			return errors.New("only failed or cancelled runs can be retried")
		}
		r.State = RunQueued
		r.Error = ""
		r.FinishedAt = nil
		for i := range r.Steps {
			if r.Steps[i].State == "failed" || r.Steps[i].State == "running" {
				r.Steps[i].State = "pending"
				r.Steps[i].StartedAt = nil
				r.Steps[i].FinishedAt = nil
			}
		}
		return nil
	})
	return r, err
}

func (m *Manager) ResumeAfterApproval(_ context.Context, tenantID, approvalID string, req DecideRequest) (*Approval, *Run, error) {
	if atomic, ok := m.store.(ApprovalDecisionRepository); ok {
		return atomic.DecideRunApproval(tenantID, approvalID, req)
	}
	pending, err := m.store.Approval(tenantID, approvalID)
	if err != nil {
		return nil, nil, err
	}
	run, err := m.store.Run(tenantID, pending.RunID)
	if err != nil {
		return nil, nil, err
	}
	if run.State != RunAwaitingApproval || run.ApprovalID != approvalID {
		return nil, nil, errors.New("run is not awaiting this approval")
	}
	a, err := m.store.DecideApproval(tenantID, approvalID, req.Decision, req.Note)
	if err != nil {
		return nil, nil, err
	}
	r, err := m.store.UpdateRun(tenantID, a.RunID, func(r *Run) error {
		if r.State != RunAwaitingApproval {
			return errors.New("run is not awaiting approval")
		}
		if a.State == "rejected" {
			r.State = RunCancelled
			r.Error = "approval rejected"
			now := time.Now().UTC()
			r.FinishedAt = &now
			return nil
		}
		r.State = RunQueued
		return nil
	})
	return a, r, err
}

func (m *Manager) executeStep(ctx context.Context, r *Run, d StepDefinition, idx int) (json.RawMessage, []Artifact, *Approval, error) {
	switch d.Kind {
	case StepApproval:
		a := &Approval{ID: newID("approval"), TenantID: r.TenantID, RunID: r.ID, StepRunID: r.Steps[idx].ID, State: "pending", Reason: "工作结果对外投递前需要负责人确认", CreatedAt: time.Now().UTC()}
		if err := m.store.SaveApproval(a); err != nil {
			return nil, nil, nil, err
		}
		out, _ := json.Marshal(map[string]any{"approval_id": a.ID, "state": a.State})
		return out, nil, a, nil
	case StepDelivery:
		return m.deliver(ctx, r, r.Steps[idx].ID)
	}
	if d.Skill == "csv.read" || d.Skill == "file.upload" || d.Skill == "url.fetch" || d.Skill == "http.request" {
		return m.readCSV(r)
	}
	if d.Skill == "sales.anomaly" {
		analysis := ""
		if d.Kind == StepAgent && m.agent != nil {
			result, err := m.agent.ExecuteAgent(ctx, agentRequest(r, d, idx))
			if err != nil {
				return nil, nil, nil, fmt.Errorf("agent engine step: %w", err)
			}
			if result == nil {
				return nil, nil, nil, errors.New("agent engine returned no result")
			}
			r.Steps[idx].SessionID, r.Steps[idx].Engine = result.SessionID, result.Engine
			r.DSHSessionID, r.RuntimeGeneration, analysis = result.SessionID, result.RuntimeGeneration, result.Response
		}
		return m.analyze(r, analysis)
	}
	if d.Skill == "csv.write" || d.Skill == "artifact.store" || d.Skill == "markdown.write" {
		return m.writeReport(r)
	}
	if d.Kind == StepAgent {
		return m.executeAgentStage(ctx, r, d, idx)
	}
	out, _ := json.Marshal(map[string]any{"status": "completed", "instructions": d.Instructions})
	return out, nil, nil, nil
}

type workInput struct {
	CSV         string  `json:"csv"`
	ResourceRef string  `json:"resource_ref"`
	Threshold   float64 `json:"threshold_percent"`
	WebhookURL  string  `json:"webhook_url"`
}
type salesRow struct {
	Date, Store string
	Sales       float64
}
type anomaly struct {
	Store             string  `json:"store"`
	Latest            float64 `json:"latest"`
	HistoricalAverage float64 `json:"historical_average"`
	ChangePercent     float64 `json:"change_percent"`
	Evidence          string  `json:"evidence"`
}

func decodeInput(r *Run) (workInput, error) {
	var in workInput
	if err := json.Unmarshal(r.Input, &in); err != nil {
		return in, fmt.Errorf("decode work input: %w", err)
	}
	if in.Threshold <= 0 {
		in.Threshold = 20
	}
	return in, nil
}
func (m *Manager) readCSV(r *Run) (json.RawMessage, []Artifact, *Approval, error) {
	in, err := decodeInput(r)
	if err != nil {
		return nil, nil, nil, err
	}
	csvText := in.CSV
	resourceRef := in.ResourceRef
	if resourceRef == "" {
		for _, binding := range r.InputBindings {
			if binding.PortID == "sales_data" && binding.ResourceRef != "" {
				resourceRef = binding.ResourceRef
				break
			}
		}
	}
	if resourceRef != "" {
		if m.resources == nil {
			return nil, nil, nil, errors.New("csv.read: resource provider is not configured")
		}
		data, _, err := m.resources.ReadResource(context.Background(), r.TenantID, resourceRef)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("csv.read resource: %w", err)
		}
		csvText = string(data)
	}
	if strings.TrimSpace(csvText) == "" {
		return nil, nil, nil, errors.New("input resource_ref or csv is required")
	}
	reader := csv.NewReader(strings.NewReader(csvText))
	records, err := reader.ReadAll()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("csv.read: %w", err)
	}
	if len(records) < 3 {
		return nil, nil, nil, errors.New("csv.read: header and at least two data rows required")
	}
	header := map[string]int{}
	for i, v := range records[0] {
		header[strings.ToLower(strings.TrimSpace(v))] = i
	}
	for _, required := range []string{"date", "store", "sales"} {
		if _, ok := header[required]; !ok {
			return nil, nil, nil, fmt.Errorf("csv.read: missing column %s", required)
		}
	}
	rows := []salesRow{}
	for line, rec := range records[1:] {
		if len(rec) <= header["sales"] {
			return nil, nil, nil, fmt.Errorf("csv.read: invalid row %d", line+2)
		}
		sales, err := strconv.ParseFloat(strings.TrimSpace(rec[header["sales"]]), 64)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("csv.read: row %d sales: %w", line+2, err)
		}
		rows = append(rows, salesRow{Date: rec[header["date"]], Store: rec[header["store"]], Sales: sales})
	}
	out, _ := json.Marshal(map[string]any{"rows": rows, "count": len(rows), "columns": []string{"date", "store", "sales"}, "resource_ref": resourceRef})
	return out, nil, nil, nil
}

func (m *Manager) analyze(r *Run, modelAnalysis string) (json.RawMessage, []Artifact, *Approval, error) {
	var rows []salesRow
	for _, step := range r.Steps {
		if len(step.Output) > 0 {
			var payload struct {
				Rows []salesRow `json:"rows"`
			}
			_ = json.Unmarshal(step.Output, &payload)
			if len(payload.Rows) > 0 {
				rows = payload.Rows
				break
			}
		}
	}
	if len(rows) == 0 {
		return nil, nil, nil, errors.New("sales.anomaly: no validated rows")
	}
	in, _ := decodeInput(r)
	byStore := map[string][]salesRow{}
	for _, row := range rows {
		byStore[row.Store] = append(byStore[row.Store], row)
	}
	out := []anomaly{}
	for store, values := range byStore {
		sort.Slice(values, func(i, j int) bool { return values[i].Date < values[j].Date })
		if len(values) < 2 {
			continue
		}
		latest := values[len(values)-1].Sales
		sum := 0.0
		for _, v := range values[:len(values)-1] {
			sum += v.Sales
		}
		avg := sum / float64(len(values)-1)
		if avg == 0 {
			continue
		}
		change := (latest - avg) / avg * 100
		if change <= -in.Threshold {
			out = append(out, anomaly{Store: store, Latest: latest, HistoricalAverage: avg, ChangePercent: change, Evidence: fmt.Sprintf("latest %.2f vs %d-day average %.2f", latest, len(values)-1, avg)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChangePercent < out[j].ChangePercent })
	payload, _ := json.Marshal(map[string]any{"threshold_percent": in.Threshold, "anomalies": out, "count": len(out), "selection_reason": "DSH selected the tenant-authorized sales.anomaly plugin; Orbit revalidated the deterministic result", "dsh_session_id": r.DSHSessionID, "dsh_analysis": modelAnalysis})
	return payload, nil, nil, nil
}

func (m *Manager) writeReport(r *Run) (json.RawMessage, []Artifact, *Approval, error) {
	var data struct {
		Anomalies []anomaly `json:"anomalies"`
	}
	for _, step := range r.Steps {
		if len(step.Output) > 0 {
			var candidate struct {
				Anomalies []anomaly `json:"anomalies"`
			}
			if json.Unmarshal(step.Output, &candidate) == nil && candidate.Anomalies != nil {
				data = candidate
				break
			}
		}
	}
	var md strings.Builder
	md.WriteString("# 经营日报异常报告\n\n")
	md.WriteString(fmt.Sprintf("发现 %d 个异常门店。\n\n", len(data.Anomalies)))
	md.WriteString("| 门店 | 昨日销售额 | 历史均值 | 变化 | 证据 |\n|---|---:|---:|---:|---|\n")
	var csvBuf bytes.Buffer
	cw := csv.NewWriter(&csvBuf)
	_ = cw.Write([]string{"store", "latest", "historical_average", "change_percent", "evidence"})
	for _, a := range data.Anomalies {
		md.WriteString(fmt.Sprintf("| %s | %.2f | %.2f | %.2f%% | %s |\n", a.Store, a.Latest, a.HistoricalAverage, a.ChangePercent, a.Evidence))
		_ = cw.Write([]string{a.Store, fmt.Sprintf("%.2f", a.Latest), fmt.Sprintf("%.2f", a.HistoricalAverage), fmt.Sprintf("%.2f", a.ChangePercent), a.Evidence})
	}
	cw.Flush()
	tableJSON, _ := json.Marshal(map[string]any{"kind": "dataset", "columns": []string{"store", "latest", "historical_average", "change_percent", "evidence"}, "rows": data.Anomalies})
	items := []struct{ name, media, content string }{{"经营日报.md", "text/markdown", md.String()}, {"经营异常.csv", "text/csv", csvBuf.String()}, {"经营异常.table.json", "application/vnd.orbit.dataset+json", string(tableJSON)}}
	artifacts := []Artifact{}
	for _, item := range items {
		key := filepath.ToSlash(filepath.Join(r.TenantID, r.ID, item.name))
		if err := m.artifacts.Put(context.Background(), key, item.media, []byte(item.content)); err != nil {
			return nil, nil, nil, err
		}
		sum := sha256.Sum256([]byte(item.content))
		artifacts = append(artifacts, Artifact{ID: newID("artifact"), TenantID: r.TenantID, RunID: r.ID, Name: item.name, MediaType: item.media, Path: key, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(item.content)), CreatedAt: time.Now().UTC()})
	}
	out, _ := json.Marshal(map[string]any{"artifact_count": len(artifacts), "summary": fmt.Sprintf("发现 %d 个异常门店", len(data.Anomalies))})
	return out, artifacts, nil, nil
}

func (m *Manager) commitStep(run *Run, step *StepRun, output json.RawMessage, artifacts []Artifact) error {
	recorder, ok := m.store.(ExecutionRecorder)
	if !ok {
		return nil
	}
	inputHash := sha256.Sum256(run.Input)
	ids := make([]string, 0, len(artifacts))
	for _, item := range artifacts {
		ids = append(ids, item.ID)
	}
	m.mu.Lock()
	fence := m.fences[run.ID]
	m.mu.Unlock()
	return recorder.SaveStepCommit(&StepCommit{ID: newID("commit"), TenantID: run.TenantID, RunID: run.ID, StepRunID: step.ID, Attempt: step.Attempt, InputHash: hex.EncodeToString(inputHash[:]), Output: output, ArtifactIDs: ids, IdempotencyKey: run.IdempotencyKey, FencingToken: fence, CommittedAt: time.Now().UTC()})
}

func (m *Manager) checkpoint(run *Run, step *StepRun, kind, reason string, safe bool, payload json.RawMessage) error {
	recorder, ok := m.store.(ExecutionRecorder)
	if !ok {
		return nil
	}
	stepID := ""
	if step != nil {
		stepID = step.ID
	}
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	return recorder.SaveCheckpoint(&RunCheckpoint{ID: newID("checkpoint"), TenantID: run.TenantID, RunID: run.ID, StepRunID: stepID, Kind: kind, Reason: reason, Payload: payload, SafeToResume: safe, CreatedAt: time.Now().UTC()})
}

func (m *Manager) deliver(ctx context.Context, r *Run, stepRunID string) (json.RawMessage, []Artifact, *Approval, error) {
	in, err := decodeInput(r)
	if err != nil {
		return nil, nil, nil, err
	}
	if strings.TrimSpace(in.WebhookURL) == "" {
		out, _ := json.Marshal(map[string]any{"status": "skipped", "reason": "webhook_url not configured"})
		return out, nil, nil, nil
	}
	if err := validatePublicURL(in.WebhookURL); err != nil {
		return nil, nil, nil, err
	}
	body, _ := json.Marshal(map[string]any{"run_id": r.ID, "work_id": r.WorkID, "artifacts": r.Artifacts})
	requestSum := sha256.Sum256(body)
	requestHash, key := hex.EncodeToString(requestSum[:]), r.ID
	if receipts, ok := m.store.(SideEffectRepository); ok {
		if existing, err := receipts.Receipt(r.TenantID, "webhook", key); err == nil {
			if existing.State == "delivered" {
				return existing.Receipt, nil, nil, nil
			}
			return nil, nil, nil, errors.New("webhook delivery has an uncertain pending receipt; reconcile before retrying")
		}
		pending := &SideEffectReceipt{ID: newID("receipt"), TenantID: r.TenantID, RunID: r.ID, StepRunID: stepRunID, Provider: "webhook", IdempotencyKey: key, RequestHash: requestHash, State: "pending", Receipt: json.RawMessage(`{}`), CreatedAt: time.Now().UTC()}
		if err := receipts.SaveReceipt(pending); err != nil {
			return nil, nil, nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, in.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return nil, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", r.ID)
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("webhook.send: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, nil, fmt.Errorf("webhook.send: status %d", resp.StatusCode)
	}
	out, _ := json.Marshal(map[string]any{"status": "delivered", "http_status": resp.StatusCode, "idempotency_key": r.ID})
	if receipts, ok := m.store.(SideEffectRepository); ok {
		_ = receipts.SaveReceipt(&SideEffectReceipt{ID: newID("receipt"), TenantID: r.TenantID, RunID: r.ID, StepRunID: stepRunID, Provider: "webhook", IdempotencyKey: key, RequestHash: requestHash, State: "delivered", Receipt: out, CreatedAt: time.Now().UTC()})
	}
	return out, nil, nil, nil
}

func validatePublicURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("webhook.send: valid http(s) URL required")
	}
	ips, err := net.LookupIP(u.Hostname())
	if err != nil {
		return fmt.Errorf("webhook.send: resolve host: %w", err)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return errors.New("webhook.send: private and local addresses are blocked")
		}
	}
	return nil
}

func (m *Manager) definition(run *Run, id string) (StepDefinition, error) {
	var definitions []StepDefinition
	if versions, ok := m.store.(VersionRepository); ok {
		version, err := versions.Version(run.TenantID, run.WorkID, run.WorkVersion)
		if err != nil {
			return StepDefinition{}, err
		}
		definitions = version.Steps
	} else {
		w, err := m.store.Work(run.TenantID, run.WorkID)
		if err != nil {
			return StepDefinition{}, err
		}
		definitions = w.Steps
	}
	for _, d := range definitions {
		if d.ID == id {
			return d, nil
		}
	}
	return StepDefinition{}, ErrNotFound
}
func (m *Manager) fail(tenantID, runID string, idx int, cause error) {
	now := time.Now().UTC()
	r, err := m.update(tenantID, runID, func(r *Run) error {
		if r.State == RunCompleted {
			return errors.New("completed run cannot fail")
		}
		if r.State != RunCancelled {
			r.State = RunFailed
		}
		r.Error = cause.Error()
		r.FinishedAt = &now
		if idx >= 0 && idx < len(r.Steps) {
			r.Steps[idx].State = "failed"
			r.Steps[idx].Error = cause.Error()
			r.Steps[idx].FinishedAt = &now
		}
		return nil
	})
	if err == nil && idx >= 0 && idx < len(r.Steps) {
		payload, _ := json.Marshal(map[string]any{"step": r.Steps[idx], "artifacts": r.Artifacts, "run_state": r.State})
		_ = m.checkpoint(r, &r.Steps[idx], "recovery_evidence", cause.Error(), false, payload)
	}
}
