package work

import (
	"context"
	"encoding/json"
	"testing"
)

func TestOperatingReportApprovalAndRestart(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreateDraft("tenant_a", CreateDraftRequest{Prompt: "生成经营日报并在审批后投递"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Work("tenant_b", draft.ID); err != ErrNotFound {
		t.Fatalf("cross-tenant work lookup should be hidden, got %v", err)
	}
	if _, err := store.Publish("tenant_a", draft.ID); err != nil {
		t.Fatal(err)
	}
	trigger, secret, err := store.CreateTrigger("tenant_a", draft.ID, CreateTriggerRequest{Type: "webhook"})
	if err != nil || secret == "" {
		t.Fatalf("create webhook: %+v %v", trigger, err)
	}
	route, err := store.ResolveWebhook(trigger.ID)
	if err != nil || route.TenantID != "tenant_a" || route.WorkID != draft.ID || route.KeyHash == "" {
		t.Fatalf("resolve webhook: %+v %v", route, err)
	}
	input, _ := json.Marshal(map[string]any{"csv": "date,store,sales\n2026-08-17,上海店,100\n2026-08-18,上海店,105\n2026-08-19,上海店,50", "threshold_percent": 20})
	run, err := store.CreateRun("tenant_a", draft.ID, StartRunRequest{Input: input, IdempotencyKey: "event-1"})
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := store.CreateRun("tenant_a", draft.ID, StartRunRequest{Input: input, IdempotencyKey: "event-1"})
	if err != nil || duplicate.ID != run.ID {
		t.Fatalf("idempotency failed: %+v %v", duplicate, err)
	}
	manager := NewManager(store)
	manager.Execute(context.Background(), "tenant_a", run.ID)
	waiting, err := store.Run("tenant_a", run.ID)
	if err != nil || waiting.State != RunAwaitingApproval || waiting.ApprovalID == "" || len(waiting.Artifacts) != 3 {
		t.Fatalf("expected approval with report, csv and table artifacts: %+v err=%v", waiting, err)
	}
	if _, _, err := manager.ResumeAfterApproval(context.Background(), "tenant_a", waiting.ApprovalID, DecideRequest{Decision: "approved"}); err != nil {
		t.Fatal(err)
	}
	manager.Execute(context.Background(), "tenant_a", run.ID)
	completed, err := store.Run("tenant_a", run.ID)
	if err != nil || completed.State != RunCompleted {
		t.Fatalf("run should complete after approval: %+v err=%v", completed, err)
	}
	checkpoints, err := store.ListCheckpoints("tenant_a", run.ID)
	if err != nil || len(checkpoints) != 2 {
		t.Fatalf("a skipped delivery should retain only approval/delivery safe boundaries: %+v err=%v", checkpoints, err)
	}
	for _, checkpoint := range checkpoints {
		if checkpoint.Kind == "side_effect_receipt" {
			t.Fatalf("skipped delivery must not claim an external side-effect receipt: %+v", checkpoint)
		}
	}
	restarted, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := restarted.Run("tenant_a", run.ID)
	if err != nil || persisted.State != RunCompleted || len(persisted.Artifacts) != 3 {
		t.Fatalf("run did not survive restart: %+v err=%v", persisted, err)
	}
}
