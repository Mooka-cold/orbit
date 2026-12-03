package work

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPostgresRLSLeaseFencingAndPersistence(t *testing.T) {
	databaseURL := os.Getenv("ORBIT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("ORBIT_TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	repository, err := NewPostgresRepository(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	suffix := time.Now().UTC().Format("150405.000000000")
	tenantA, tenantB := "test_a_"+suffix, "test_b_"+suffix
	draft, err := repository.CreateDraft(tenantA, CreateDraftRequest{Prompt: "生成经营日报"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Work(tenantB, draft.ID); err != ErrNotFound {
		t.Fatalf("RLS/cross-tenant lookup must hide the row, got %v", err)
	}
	if _, err := repository.Publish(tenantA, draft.ID); err != nil {
		t.Fatal(err)
	}
	trigger, secret, err := repository.CreateTrigger(tenantA, draft.ID, CreateTriggerRequest{Type: "webhook"})
	if err != nil || secret == "" {
		t.Fatalf("create postgres webhook: %+v %v", trigger, err)
	}
	route, err := repository.ResolveWebhook(trigger.ID)
	if err != nil || route.TenantID != tenantA || route.WorkID != draft.ID {
		t.Fatalf("resolve postgres webhook: %+v %v", route, err)
	}
	input, _ := json.Marshal(map[string]any{"csv": "date,store,sales\n2026-08-17,A,100\n2026-08-18,A,50"})
	created, err := repository.CreateRun(tenantA, draft.ID, StartRunRequest{Input: input, IdempotencyKey: "event-1"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, fence, err := repository.ClaimNext(ctx, "worker-1", time.Minute)
	if err != nil || claimed == nil || claimed.ID != created.ID || fence < 1 {
		t.Fatalf("claim failed: run=%+v fence=%d err=%v", claimed, fence, err)
	}
	second, _, err := repository.ClaimNext(ctx, "worker-2", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if second != nil && second.ID == created.ID {
		t.Fatal("two workers claimed the same leased run")
	}
	if _, err := repository.UpdateRunFenced(tenantA, created.ID, fence+1, func(*Run) error { return nil }); err == nil {
		t.Fatal("stale/incorrect fencing token was accepted")
	}
	if _, err := repository.UpdateRunFenced(tenantA, created.ID, fence, func(run *Run) error { run.State = RunCompleted; return nil }); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewPostgresRepository(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	persisted, err := restarted.Run(tenantA, created.ID)
	if err != nil || persisted.State != RunCompleted {
		t.Fatalf("run did not survive repository restart: %+v %v", persisted, err)
	}
}

func TestPostgresDeliveryStagesSurviveFailureAndRepositoryRestart(t *testing.T) {
	databaseURL := os.Getenv("ORBIT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("ORBIT_TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	repository, err := NewPostgresRepository(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	tenant := "delivery_" + time.Now().UTC().Format("150405.000000000")
	steps := []StepDefinition{
		{ID: "develop", Name: "Implement", Kind: StepAgent, AgentID: "dev_agent", Role: "developer"},
		{ID: "verify", Name: "Verify", Kind: StepAgent, AgentID: "test_agent", Role: "tester", Config: map[string]any{"evidence_gate": true}},
		{ID: "review", Name: "Review", Kind: StepAgent, AgentID: "review_agent", Role: "reviewer", ReadOnly: true, Config: map[string]any{"evidence_gate": true}},
		{ID: "accept", Name: "Human acceptance", Kind: StepApproval},
	}
	draft, err := repository.CreateDraft(tenant, CreateDraftRequest{Prompt: "Verify recoverable Orbit delivery", OwnerAgentID: "dev_agent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Update(tenant, draft.ID, UpdateRequest{Steps: &steps}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Publish(tenant, draft.ID); err != nil {
		t.Fatal(err)
	}
	run, err := repository.CreateRun(tenant, draft.ID, StartRunRequest{Input: json.RawMessage(`{"requirement_id":"integration_requirement","delivery_schema":"orbit.delivery/v1"}`), DeferStart: true})
	if err != nil {
		t.Fatal(err)
	}
	// Inspect this tenant's exact dispatch predicate instead of claiming runs
	// belonging to unrelated test tenants through the global worker queue.
	if err := repository.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		var dispatchable bool
		if err := tx.QueryRow(ctx, `SELECT state='queued' OR (state='running' AND (lease_until IS NULL OR lease_until<now())) FROM work_runs WHERE tenant_id=$1 AND id=$2`, tenant, run.ID).Scan(&dispatchable); err != nil {
			return err
		}
		if dispatchable {
			t.Fatal("unattached planning run is dispatchable")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.UpdateRun(tenant, run.ID, func(r *Run) error {
		r.State = RunQueued
		r.Input = json.RawMessage(`{"requirement_id":"integration_requirement","delivery_schema":"orbit.delivery/v1","delivery_prepared":true}`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(repository, t.TempDir())
	manager.UseAgentExecutor(agentExecutorFunc(func(_ context.Context, request AgentExecutionRequest) (*AgentExecutionResult, error) {
		if request.Role == "tester" {
			return passingResult("test_private_session"), errors.New("simulated worker transport loss")
		}
		return passingResult("dev_private_session"), nil
	}))
	manager.Execute(ctx, tenant, run.ID)
	failed, err := repository.Run(tenant, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed.State != RunFailed || failed.Steps[0].State != "completed" || failed.Steps[1].State != "failed" || failed.Steps[0].AgentID != "dev_agent" || failed.Steps[1].SessionID != "test_private_session" || failed.Steps[1].Engine != "codex" || failed.Steps[1].Attempt != 1 || len(failed.Artifacts) != 8 {
		t.Fatalf("partial evidence or role metadata not persisted: %+v", failed)
	}
	var setup struct {
		Prepared bool `json:"delivery_prepared"`
	}
	if json.Unmarshal(failed.Input, &setup) != nil || !setup.Prepared {
		t.Fatal("durable context preparation stamp was lost")
	}
	// Simulate authoring a newer version while an old run is suspended.
	if err := repository.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE works SET status='draft',draft_definition=jsonb_set(draft_definition,'{status}','"draft"'::jsonb) WHERE tenant_id=$1 AND id=$2`, tenant, draft.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	changed := []StepDefinition{{ID: "verify", Name: "New incompatible step", Kind: StepAgent, AgentID: "another_agent"}}
	if _, err := repository.Update(tenant, draft.ID, UpdateRequest{Steps: &changed}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Publish(tenant, draft.ID); err != nil {
		t.Fatal(err)
	}
	frozen, err := repository.Version(tenant, draft.ID, run.WorkVersion)
	if err != nil || len(frozen.Steps) != 4 || frozen.Steps[1].AgentID != "test_agent" {
		t.Fatalf("published version mutated: %+v %v", frozen, err)
	}
	if _, err := repository.Version("another_tenant", draft.ID, run.WorkVersion); err != ErrNotFound {
		t.Fatalf("cross-tenant frozen version visible: %v", err)
	}
	restarted, err := NewPostgresRepository(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	recoveredManager := NewManager(restarted, t.TempDir())
	var retryRequests []AgentExecutionRequest
	recoveredManager.UseAgentExecutor(agentExecutorFunc(func(_ context.Context, request AgentExecutionRequest) (*AgentExecutionResult, error) {
		retryRequests = append(retryRequests, request)
		if request.Role == "developer" {
			t.Fatal("completed development stage was repeated")
		}
		if request.Role == "tester" && (request.AgentID != "test_agent" || request.SessionID != "test_private_session" || request.Engine != "codex" || request.Attempt != 2) {
			t.Fatalf("incorrect resume metadata: %+v", request)
		}
		if request.Role == "reviewer" && (request.SessionID != "" || !request.ReadOnly) {
			t.Fatal("reviewer inherited test conversation")
		}
		return passingResult(request.Role + "_completed"), nil
	}))
	if _, err := recoveredManager.Retry(ctx, tenant, run.ID); err != nil {
		t.Fatal(err)
	}
	recoveredManager.Execute(ctx, tenant, run.ID)
	ready, err := restarted.Run(tenant, run.ID)
	if err != nil || ready.State != RunAwaitingApproval || len(retryRequests) != 2 || ready.Steps[0].Attempt != 1 || ready.Steps[1].Attempt != 2 || ready.Steps[2].Role != "reviewer" || len(ready.Artifacts) != 16 {
		t.Fatalf("delivery did not safely recover: %+v err=%v", ready, err)
	}
	checkpoints, err := restarted.ListCheckpoints(tenant, run.ID)
	if err != nil || len(checkpoints) != 5 {
		t.Fatalf("stage recovery checkpoints missing: %+v %v", checkpoints, err)
	}
	if _, _, err := recoveredManager.ResumeAfterApproval(ctx, tenant, ready.ApprovalID, DecideRequest{Decision: "approved", Note: "Reviewed saved patch and test evidence"}); err != nil {
		t.Fatal(err)
	}
	recoveredManager.Execute(ctx, tenant, run.ID)
	completed, err := restarted.Run(tenant, run.ID)
	if err != nil || completed.State != RunCompleted {
		t.Fatalf("approval did not release durable completion: %+v %v", completed, err)
	}
}

func TestPostgresOnlyOneActiveDeliveryAndNoLeaseResurrection(t *testing.T) {
	dsn := os.Getenv("ORBIT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ORBIT_TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	repo, err := NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	tenant := "delivery_claim_" + time.Now().UTC().Format("150405.000000000")
	w, err := repo.CreateDraft(tenant, CreateDraftRequest{Prompt: "test unique delivery"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Publish(tenant, w.ID); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","requirement_id":"unique_requirement"}`)
	first, err := repo.CreateRun(tenant, w.ID, StartRunRequest{Input: input, DeferStart: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.CreateRun(tenant, w.ID, StartRunRequest{Input: input, DeferStart: true}); err == nil {
		t.Fatal("duplicate active requirement delivery accepted")
	}
	if _, err = repo.UpdateRun(tenant, first.ID, func(run *Run) error { run.State = RunCancelled; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = repo.Heartbeat(ctx, tenant, first.ID, 0, time.Minute); err == nil {
		t.Fatal("heartbeat revived cancelled delivery lease")
	}
	if _, err = repo.CreateRun(tenant, w.ID, StartRunRequest{Input: input, DeferStart: true}); err != nil {
		t.Fatalf("cancelled delivery prevented fresh review: %v", err)
	}
}
