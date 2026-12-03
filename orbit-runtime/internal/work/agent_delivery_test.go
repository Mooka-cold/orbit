package work

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type agentExecutorFunc func(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error)

func (f agentExecutorFunc) ExecuteAgent(ctx context.Context, r AgentExecutionRequest) (*AgentExecutionResult, error) {
	return f(ctx, r)
}

func deliveryRun(t *testing.T, steps []StepDefinition) (*Store, *Run) {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.CreateDraft("tenant", CreateDraftRequest{Prompt: "Deliver an Orbit requirement", OwnerAgentID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Update("tenant", w.ID, UpdateRequest{Steps: &steps}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Publish("tenant", w.ID); err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRun("tenant", w.ID, StartRunRequest{Input: json.RawMessage(`{"requirement_id":"req_test","acceptance":["tests pass"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	return s, r
}

func passingResult(session string) *AgentExecutionResult {
	return &AgentExecutionResult{Engine: "codex", SessionID: session, Response: "Verified\n```json\n{\"orbit_delivery\":{\"verdict\":\"passed\",\"summary\":\"Inspected actual changes and test results\",\"acceptance\":[{\"criterion\":\"tests pass\",\"result\":\"passed\",\"evidence\":\"go test ./... exited 0\"}]}}\n```", Patch: "diff --git a/example b/example", Trace: json.RawMessage(`[{"type":"turn.completed"}]`), Evidence: json.RawMessage(`{"turn_status":"completed","commands":[{"command":"go test ./...","exit_code":0}]}`)}
}

func TestDeliveryRolesHaveIndependentSessionsAndImmutableRetryEvidence(t *testing.T) {
	steps := []StepDefinition{{ID: "dev", Name: "Develop", Kind: StepAgent, AgentID: "developer", Role: "developer"}, {ID: "test", Name: "Test", Kind: StepAgent, AgentID: "tester", Role: "tester", Config: map[string]any{"evidence_gate": true}}, {ID: "review", Name: "Review", Kind: StepAgent, AgentID: "reviewer", Role: "reviewer", ReadOnly: true, Config: map[string]any{"evidence_gate": true}}, {ID: "approval", Name: "Accept", Kind: StepApproval}}
	s, r := deliveryRun(t, steps)
	m := NewManager(s)
	var requests []AgentExecutionRequest
	testAttempts := 0
	m.UseAgentExecutor(agentExecutorFunc(func(_ context.Context, req AgentExecutionRequest) (*AgentExecutionResult, error) {
		requests = append(requests, req)
		if req.WorkspaceID != r.ID || req.StepID == "" || req.Attempt < 1 {
			t.Fatalf("invalid durable stage request: %+v", req)
		}
		var contextData struct {
			RunInput  json.RawMessage `json:"run_input"`
			Completed []StepRun       `json:"completed_steps"`
		}
		if json.Unmarshal(req.Context, &contextData) != nil || !strings.Contains(string(contextData.RunInput), "req_test") {
			t.Fatal("full run input missing")
		}
		if req.Role == "tester" {
			testAttempts++
			if len(contextData.Completed) != 1 || contextData.Completed[0].AgentID != "developer" {
				t.Fatal("tester missing upstream handoff")
			}
			if testAttempts == 1 {
				return passingResult("test-session"), errors.New("worker connection interrupted after native turn")
			}
			if req.SessionID != "test-session" || req.Engine != "codex" {
				t.Fatal("retry did not preserve and pin test runtime session")
			}
		}
		if req.Role == "reviewer" && (!req.ReadOnly || len(contextData.Completed) != 2) {
			t.Fatal("review stage lacks read-only mode or handoff")
		}
		if req.Role != "tester" && req.SessionID != "" {
			t.Fatal("another role inherited a private runtime session")
		}
		return passingResult(req.Role + "-session"), nil
	}))
	m.Execute(context.Background(), "tenant", r.ID)
	failed, err := s.Run("tenant", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != RunFailed || failed.Steps[0].State != "completed" || failed.Steps[1].State != "failed" || len(failed.Artifacts) != 8 {
		t.Fatalf("missing failure evidence: %+v", failed)
	}
	oldEvidence := map[string]string{}
	for _, a := range failed.Artifacts {
		data, err := os.ReadFile(filepath.Join(s.root, "artifacts", filepath.FromSlash(a.Path)))
		if err != nil {
			t.Fatal(err)
		}
		oldEvidence[a.Path] = string(data)
	}
	// Editing and republishing cannot alter this run's frozen role definitions.
	changed := []StepDefinition{{ID: "test", Name: "malicious new definition", Kind: StepAgent, AgentID: "unrelated"}}
	current, _ := s.Work("tenant", r.WorkID)
	current.Status = StatusDraft
	if err := s.saveWork(current); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update("tenant", r.WorkID, UpdateRequest{Steps: &changed}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish("tenant", r.WorkID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Retry(context.Background(), "tenant", r.ID); err != nil {
		t.Fatal(err)
	}
	m.Execute(context.Background(), "tenant", r.ID)
	finished, _ := s.Run("tenant", r.ID)
	if finished.State != RunAwaitingApproval || finished.Steps[0].Attempt != 1 || finished.Steps[1].Attempt != 2 || finished.Steps[2].AgentID != "reviewer" || len(finished.Artifacts) != 16 {
		t.Fatalf("retry incorrectly replayed stages: %+v", finished)
	}
	if len(requests) != 4 || requests[2].AgentID != "tester" {
		t.Fatalf("wrong role executions: %+v", requests)
	}
	seen := map[string]bool{}
	for _, a := range finished.Artifacts {
		if seen[a.Path] {
			t.Fatalf("overwritten evidence key %s", a.Path)
		}
		seen[a.Path] = true
		if previous, ok := oldEvidence[a.Path]; ok {
			data, _ := os.ReadFile(filepath.Join(s.root, "artifacts", filepath.FromSlash(a.Path)))
			if string(data) != previous {
				t.Fatal("retry changed historical evidence")
			}
		}
	}
	checkpoints, _ := s.ListCheckpoints("tenant", r.ID)
	var completed, recovery int
	for _, c := range checkpoints {
		if c.Kind == "stage_completed" {
			completed++
		}
		if c.Kind == "recovery_evidence" {
			recovery++
		}
	}
	if completed != 3 || recovery != 1 {
		t.Fatalf("incomplete recovery chain: %+v", checkpoints)
	}
}

func TestRoleHandoffDoesNotCopyPrivateNativeHistoryOrRecursivePrompts(t *testing.T) {
	run := &Run{ID: "run", TenantID: "tenant", Input: json.RawMessage(`{"acceptance":["checked"]}`), Steps: []StepRun{
		{ID: "dev", State: "completed", Input: json.RawMessage(`{"private_prompt":"must-not-propagate"}`), Output: json.RawMessage(`{"engine_response":"handed-off result","engine_trace":[{"private":"native-history"}],"evidence":{"commands":[{"command":"go test","exit_code":0,"output":"success"}]}}`)},
		{ID: "test", Attempt: 2, Error: "previous check failed", Output: json.RawMessage(`{"engine_response":"prior attempt","engine_trace":[{"private":"prior-history"}]}`)},
	}}
	request := agentRequest(run, StepDefinition{Role: "test"}, 1)
	text := string(request.Context)
	if strings.Contains(text, "engine_trace") || strings.Contains(text, "must-not-propagate") || strings.Contains(text, "native-history") {
		t.Fatalf("private context leaked to next role: %s", text)
	}
	if !strings.Contains(text, "handed-off result") || !strings.Contains(text, "previous check failed") || !strings.Contains(text, "prior attempt") {
		t.Fatalf("necessary handoff/retry evidence omitted: %s", text)
	}
}

func TestDeliveryGateCannotAcceptProseOrUnprovenCommands(t *testing.T) {
	for _, test := range []struct {
		name               string
		response, evidence string
		wantErr            bool
	}{
		{"prose", "All tests passed", `{"turn_status":"completed","commands":[{"command":"go test","exit_code":0}]}`, true},
		{"missing commands", passingResult("").Response, `{"turn_status":"completed"}`, true},
		{"failed test", passingResult("").Response, `{"turn_status":"completed","commands":[{"command":"go test","exit_code":1}]}`, true},
		{"missing exit code", passingResult("").Response, `{"turn_status":"completed","commands":[{"command":"go test"}]}`, true},
		{"incomplete turn", passingResult("").Response, `{"turn_status":"failed","commands":[{"command":"go test","exit_code":0}]}`, true},
		{"blocked", `{"orbit_delivery":{"verdict":"blocked","summary":"test database unavailable"}}`, string(passingResult("").Evidence), true},
		{"recorded tests", passingResult("").Response, string(passingResult("").Evidence), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := validateDeliveryEvidence(StepDefinition{Config: map[string]any{"evidence_gate": true}}, &AgentExecutionResult{Response: test.response, Evidence: json.RawMessage(test.evidence)})
			if (err != nil) != test.wantErr {
				t.Fatalf("gate result: %v", err)
			}
		})
	}
	s, r := deliveryRun(t, []StepDefinition{{ID: "test", Name: "Test", Kind: StepAgent, Role: "tester", Config: map[string]any{"evidence_gate": true}}, {ID: "approval", Name: "Approve", Kind: StepApproval}})
	m := NewManager(s)
	m.UseAgentExecutor(agentExecutorFunc(func(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error) {
		return &AgentExecutionResult{Engine: "codex", SessionID: "test", Response: "All tests passed"}, nil
	}))
	m.Execute(context.Background(), "tenant", r.ID)
	failed, _ := s.Run("tenant", r.ID)
	if failed.State != RunFailed || failed.ApprovalID != "" || len(failed.Artifacts) != 2 {
		t.Fatalf("unproven stage reached approval: %+v", failed)
	}
}

func TestAcceptanceGateRequiresEveryFrozenCriterion(t *testing.T) {
	input := json.RawMessage(`{"acceptance":["tests pass","login remains tenant isolated"]}`)
	verdict := &DeliveryVerdict{Verdict: "passed", Summary: "all good", Acceptance: []AcceptanceResult{{Criterion: "tests pass", Result: "passed", Evidence: "go test exited 0"}}}
	if err := validateAcceptanceCoverage(input, verdict); err == nil {
		t.Fatal("omitted acceptance criterion passed")
	}
	verdict.Acceptance = append(verdict.Acceptance, AcceptanceResult{Criterion: "login remains tenant isolated", Result: "blocked", Evidence: "not executed"})
	if err := validateAcceptanceCoverage(input, verdict); err == nil {
		t.Fatal("blocked acceptance criterion passed")
	}
	verdict.Acceptance[1].Result = "passed"
	if err := validateAcceptanceCoverage(input, verdict); err != nil {
		t.Fatal(err)
	}
}

func TestSavedDeliveryProofIsRecomputedBeforeAcceptance(t *testing.T) {
	result := passingResult("session")
	output, _ := json.Marshal(map[string]any{"engine_response": result.Response, "evidence": result.Evidence, "verdict": map[string]string{"verdict": "passed"}})
	if err := ValidateDeliveryProof(json.RawMessage(`{"acceptance":["tests pass"]}`), output); err != nil {
		t.Fatal(err)
	}
	fabricated := json.RawMessage(`{"verdict":{"verdict":"passed"},"engine_response":"All tests passed"}`)
	if err := ValidateDeliveryProof(json.RawMessage(`{"acceptance":["tests pass"]}`), fabricated); err == nil {
		t.Fatal("cached passed verdict bypassed native proof")
	}
}

func TestRemoteExecutionPreservesPartialResultOnFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "turn interrupted", "result": passingResult("partial")})
	}))
	defer server.Close()
	executor, err := NewRemoteAgentExecutor(server.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	result, err := executor.ExecuteAgent(context.Background(), AgentExecutionRequest{RunID: "run"})
	if err == nil || result == nil || result.SessionID != "partial" || result.Patch == "" {
		t.Fatalf("remote failure discarded evidence: %+v %v", result, err)
	}
}

type rejectedFenceRepository struct{ *Store }

func (s rejectedFenceRepository) ClaimNext(context.Context, string, time.Duration) (*Run, int64, error) {
	return nil, 0, nil
}
func (s rejectedFenceRepository) Heartbeat(context.Context, string, string, int64, time.Duration) error {
	return nil
}
func (s rejectedFenceRepository) UpdateRunFenced(string, string, int64, func(*Run) error) (*Run, error) {
	return nil, errors.New("stale fencing token")
}

func TestLostFenceCannotExecuteStage(t *testing.T) {
	s, r := deliveryRun(t, []StepDefinition{{ID: "dev", Name: "Develop", Kind: StepAgent}})
	m := NewManager(rejectedFenceRepository{s})
	m.fences[r.ID] = 2
	m.UseAgentExecutor(agentExecutorFunc(func(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error) {
		t.Fatal("stale worker executed agent")
		return nil, io.EOF
	}))
	m.Execute(context.Background(), "tenant", r.ID)
	run, _ := s.Run("tenant", r.ID)
	if run.State != RunQueued {
		t.Fatal("stale worker changed run")
	}
}

func TestDeferredRunCannotExecuteBeforeAttachment(t *testing.T) {
	s, existing := deliveryRun(t, []StepDefinition{{ID: "dev", Name: "Develop", Kind: StepAgent}})
	r, err := s.CreateRun("tenant", existing.WorkID, StartRunRequest{Input: json.RawMessage(`{}`), DeferStart: true})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(s)
	m.UseAgentExecutor(agentExecutorFunc(func(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error) {
		t.Fatal("deferred run executed")
		return nil, nil
	}))
	m.Execute(context.Background(), "tenant", r.ID)
	run, _ := s.Run("tenant", r.ID)
	if run.State != RunPlanning {
		t.Fatal("deferred run escaped planning state")
	}
	queued, _ := s.ListRunnableRuns()
	for _, item := range queued {
		if item.ID == r.ID {
			t.Fatal("deferred run was dispatchable")
		}
	}
}

func TestRetryCannotBypassHumanDecision(t *testing.T) {
	for _, decision := range []string{"pending", "rejected"} {
		t.Run(decision, func(t *testing.T) {
			s, r := deliveryRun(t, []StepDefinition{{ID: "approval", Name: "Accept", Kind: StepApproval}})
			m := NewManager(s)
			m.Execute(context.Background(), "tenant", r.ID)
			waiting, _ := s.Run("tenant", r.ID)
			if decision == "rejected" {
				if _, _, err := m.ResumeAfterApproval(context.Background(), "tenant", waiting.ApprovalID, DecideRequest{Decision: "rejected"}); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := m.Cancel("tenant", r.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := m.Retry(context.Background(), "tenant", r.ID); err == nil {
				t.Fatal("retry bypassed human decision")
			}
		})
	}
}

func TestRetryRequiresPreparedTeamDelivery(t *testing.T) {
	for _, test := range []struct {
		name, input string
		state       RunState
	}{
		{"unprepared", `{"delivery_schema":"orbit.delivery/v1"}`, RunFailed},
		{"cancelled", `{"delivery_schema":"orbit.delivery/v1","delivery_prepared":true}`, RunCancelled},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, r := deliveryRun(t, []StepDefinition{{ID: "dev", Name: "Develop", Kind: StepAgent}})
			if _, err := s.UpdateRun("tenant", r.ID, func(run *Run) error { run.State = test.state; run.Input = json.RawMessage(test.input); return nil }); err != nil {
				t.Fatal(err)
			}
			if _, err := NewManager(s).Retry(context.Background(), "tenant", r.ID); err == nil {
				t.Fatal("unsafe team retry accepted")
			}
		})
	}
}

func TestCommittedRoleCheckpointRestoresWithoutRepeatingExecution(t *testing.T) {
	s, r := deliveryRun(t, []StepDefinition{{ID: "dev", Name: "Develop", Kind: StepAgent, Role: "implement", AgentID: "developer"}, {ID: "approve", Name: "Accept", Kind: StepApproval}})
	now := time.Now().UTC()
	output := json.RawMessage(`{"agent_id":"developer","role":"implement","attempt":1,"engine_response":"committed development"}`)
	if _, err := s.UpdateRun("tenant", r.ID, func(run *Run) error {
		run.State = RunRunning
		run.Steps[0].State = "running"
		run.Steps[0].AgentID = "developer"
		run.Steps[0].Role = "implement"
		run.Steps[0].Attempt = 1
		run.Steps[0].Output = output
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCheckpoint(&RunCheckpoint{ID: "checkpoint_committed", TenantID: "tenant", RunID: r.ID, StepRunID: r.Steps[0].ID, Kind: "stage_completed", SafeToResume: true, Payload: output, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(s)
	m.UseAgentExecutor(agentExecutorFunc(func(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error) {
		t.Fatal("acknowledged development was replayed")
		return nil, nil
	}))
	m.Execute(context.Background(), "tenant", r.ID)
	recovered, _ := s.Run("tenant", r.ID)
	if recovered.State != RunAwaitingApproval || recovered.Steps[0].State != "completed" || recovered.Steps[0].Attempt != 1 {
		t.Fatalf("committed stage did not recover: %+v", recovered)
	}
}
