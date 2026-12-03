package work

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func repairFixture(t *testing.T) (*Store, *Run) {
	s, r := deliveryRun(t, []StepDefinition{{ID: "dev", Name: "Dev", Kind: StepAgent, Role: "implement", AgentID: "dev"}, {ID: "test", Name: "Test", Kind: StepAgent, Role: "test", AgentID: "test", Config: map[string]any{"evidence_gate": true}}, {ID: "review", Name: "Review", Kind: StepAgent, Role: "review", AgentID: "review", Config: map[string]any{"evidence_gate": true}}, {ID: "approve", Kind: StepApproval}})
	r, err := s.UpdateRun("tenant", r.ID, func(v *Run) error {
		v.Input = json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","delivery_prepared":true,"acceptance":["tests pass"]}`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, r
}

func repairPassed(session string) *AgentExecutionResult {
	v := passingResult(session)
	v.Evidence = json.RawMessage(`{"patch_sha256":"revision_fixture","turn_status":"completed","commands":[{"command":"verify","exit_code":0}]}`)
	return v
}

func failedCodeResult(session string) *AgentExecutionResult {
	v := passingResult(session)
	v.Response = `{"orbit_delivery":{"verdict":"failed","summary":"space path bug","findings":[{"category":"code","file":"parser.ts","summary":"space path bug","reproduction":"parse git generated path with spaces throws","expected":"parse succeeds"}]}}`
	v.Evidence = repairPassed(session).Evidence
	return v
}

func TestAutomaticRepairReopensAllStagesAndKeepsHistory(t *testing.T) {
	s, r := repairFixture(t)
	m := NewManager(s)
	calls := []string{}
	m.UseAgentExecutor(agentExecutorFunc(func(_ context.Context, q AgentExecutionRequest) (*AgentExecutionResult, error) {
		calls = append(calls, fmt.Sprintf("%s:%d", q.Role, q.Attempt))
		if q.Role == "implement" && q.Attempt == 2 && !strings.Contains(string(q.Context), "space path bug") {
			t.Fatal("developer never received reviewer finding")
		}
		if q.Role == "review" && q.Attempt == 1 {
			return failedCodeResult(q.Role), nil
		}
		return repairPassed(q.Role), nil
	}))
	m.Execute(context.Background(), "tenant", r.ID)
	got, _ := s.Run("tenant", r.ID)
	if got.State != RunAwaitingApproval || strings.Join(calls, ",") != "implement:1,test:1,review:1,implement:2,test:2,review:2" {
		t.Fatalf("not a real revision cycle: %+v %v", got, calls)
	}
	if len(got.Artifacts) != 24 {
		t.Fatalf("historical attempt artifacts lost: %d", len(got.Artifacts))
	}
	cps, _ := s.ListCheckpoints("tenant", r.ID)
	count := 0
	for _, cp := range cps {
		if cp.Kind == "repair_requested" {
			count++
			if !strings.Contains(string(cp.Payload), "space path bug") {
				t.Fatal("feedback not durable")
			}
		}
	}
	if count != 1 {
		t.Fatalf("repair checkpoints: %d", count)
	}
}

func TestRepairStopsAfterTwoRoundsAndBlockedDoesNotLoop(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(fmt.Sprint(blocked), func(t *testing.T) {
			s, r := repairFixture(t)
			m := NewManager(s)
			m.UseAgentExecutor(agentExecutorFunc(func(_ context.Context, q AgentExecutionRequest) (*AgentExecutionResult, error) {
				if q.Role == "review" {
					v := failedCodeResult("review")
					if blocked {
						v.Response = strings.Replace(v.Response, `"failed"`, `"blocked"`, 1)
					}
					return v, nil
				}
				return repairPassed(q.Role), nil
			}))
			m.Execute(context.Background(), "tenant", r.ID)
			got, _ := s.Run("tenant", r.ID)
			want := 3
			if blocked {
				want = 1
			}
			if got.State != RunFailed || got.Steps[0].Attempt != want || got.ApprovalID != "" {
				t.Fatalf("unsafe repair: %+v", got)
			}
		})
	}
}

func TestRepairDeadlineSurvivesManagerRestart(t *testing.T) {
	s, r := repairFixture(t)
	past := time.Now().Add(-2 * time.Hour)
	if err := s.SaveCheckpoint(&RunCheckpoint{ID: "repair_old", TenantID: "tenant", RunID: r.ID, Kind: "repair_requested", CreatedAt: past}); err != nil {
		t.Fatal(err)
	}
	_, cancel, err := NewManager(s).repairStepContext(context.Background(), r)
	if cancel != nil {
		cancel()
	}
	if err == nil {
		t.Fatal("restart reset repair deadline")
	}
}

func TestRepairRejectsOldPatchEvidence(t *testing.T) {
	r := &Run{Input: json.RawMessage(`{"delivery_schema":"orbit.delivery/v1"}`), Steps: []StepRun{{Role: "implement", Attempt: 2, Output: json.RawMessage(`{"evidence":{"patch_sha256":"new"}}`)}}}
	if ValidateRevisionProof(r, StepRun{Role: "review", Output: json.RawMessage(`{"evidence":{"patch_sha256":"old"}}`)}) == nil {
		t.Fatal("old revision passed")
	}
	if err := ValidateRevisionProof(r, StepRun{Role: "review", Output: json.RawMessage(`{"evidence":{"patch_sha256":"new"}}`)}); err != nil {
		t.Fatal(err)
	}
}

func TestRepairRequiresPreparedScopeAndExplicitCodeFindings(t *testing.T) {
	for _, kind := range []string{"no_findings", "infrastructure", "human_approval", "unprepared", "native_failed"} {
		t.Run(kind, func(t *testing.T) {
			s, r := repairFixture(t)
			_ = s
			v := failedCodeResult("review")
			switch kind {
			case "no_findings":
				v.Response = `{"orbit_delivery":{"verdict":"failed","summary":"unspecified"}}`
			case "infrastructure":
				v.Response = strings.Replace(v.Response, `"category":"code"`, `"category":"permissions"`, 1)
			case "human_approval":
				r.ApprovalID = "approval"
			case "unprepared":
				r.Input = json.RawMessage(`{"delivery_schema":"orbit.delivery/v1"}`)
			case "native_failed":
				v.Evidence = json.RawMessage(`{"turn_status":"failed","commands":[{}]}`)
			}
			r.Steps[2].Output, _ = json.Marshal(map[string]any{"engine_response": v.Response, "evidence": v.Evidence})
			if len(repairFindings(r, 2)) != 0 {
				t.Fatal("unsafe failure authorized code repair")
			}
		})
	}
}

func TestPostgresAutomaticRepairPersistsRoundAndInvalidatesProofs(t *testing.T) {
	dsn := os.Getenv("ORBIT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL integration database")
	}
	repo, err := NewPostgresRepository(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	tenant := "repair_" + fmt.Sprint(time.Now().UnixNano())
	w, err := repo.CreateDraft(tenant, CreateDraftRequest{Prompt: "repair integration"})
	if err != nil {
		t.Fatal(err)
	}
	steps := []StepDefinition{{ID: "dev", Kind: StepAgent, Role: "implement"}, {ID: "test", Kind: StepAgent, Role: "test", Config: map[string]any{"evidence_gate": true}}, {ID: "review", Kind: StepAgent, Role: "review", Config: map[string]any{"evidence_gate": true}}, {ID: "approval", Kind: StepApproval}}
	if _, err = repo.Update(tenant, w.ID, UpdateRequest{Steps: &steps}); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Publish(tenant, w.ID); err != nil {
		t.Fatal(err)
	}
	r, err := repo.CreateRun(tenant, w.ID, StartRunRequest{Input: json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","delivery_prepared":true,"acceptance":["tests pass"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	claimed, fence, err := repo.ClaimNext(context.Background(), "repair_integration", time.Minute)
	if err != nil || claimed == nil || claimed.ID != r.ID {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	manager := NewManager(repo, t.TempDir())
	manager.fences[r.ID] = fence
	manager.UseAgentExecutor(agentExecutorFunc(func(_ context.Context, q AgentExecutionRequest) (*AgentExecutionResult, error) {
		if q.Role == "review" && q.Attempt == 1 {
			return failedCodeResult(q.Role), nil
		}
		return repairPassed(q.Role), nil
	}))
	manager.Execute(context.Background(), tenant, r.ID)
	repo.Close()
	restarted, err := NewPostgresRepository(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	saved, err := restarted.Run(tenant, r.ID)
	if err != nil || saved.State != RunAwaitingApproval {
		t.Fatalf("repair state after restart: %+v %v", saved, err)
	}
	for _, step := range saved.Steps[:3] {
		if step.Attempt != 2 || step.State != "completed" {
			t.Fatalf("reused stale stage: %+v", step)
		}
	}
	cps, err := restarted.ListCheckpoints(tenant, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, cp := range cps {
		if cp.Kind == "repair_requested" {
			found = true
		}
	}
	if !found {
		t.Fatal("lost repair feedback")
	}
	if len(saved.Artifacts) != 24 {
		t.Fatalf("lost immutable evidence: %d", len(saved.Artifacts))
	}
}
