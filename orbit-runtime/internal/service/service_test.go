package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/memory"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
)

// helper: build a Service with a real MemorySpanWriter and MemoryStore
func newTestService(t *testing.T) (*Service, *kernel.MemorySpanWriter, *memory.Store) {
	t.Helper()
	writer := kernel.NewMemorySpanWriter()
	mem := memory.NewStore()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := skill.NewGateway()
	cp := checkpoint.NewMemoryStore()
	svc := New(log, policy.NewDefault(), gw, cp, writer, mem)
	return svc, writer, mem
}

// helper: write a synthetic root span for a run with the given agent + state.
// startedAt lets tests order multiple spans for the same RunID monotonically.
func writeRootSpan(t *testing.T, w *kernel.MemorySpanWriter, runID, agentID string, st span.State, startedAt time.Time) {
	t.Helper()
	in, err := json.Marshal(map[string]any{
		"actor": map[string]string{"agent_id": agentID},
	})
	if err != nil {
		t.Fatal(err)
	}
	sp := &span.Span{
		ID:        "sp_" + runID + "_" + string(st),
		RunID:     runID,
		Kind:      "intent",
		State:     st,
		Input:     in,
		StartedAt: startedAt,
	}
	if err := w.Write(context.Background(), sp); err != nil {
		t.Fatal(err)
	}
}

// 3. RunCount must bucket by terminal state of the most recent span per RunID.
// A run with awaiting_approval must NOT count as a "done" run.
func TestRunCountByState(t *testing.T) {
	svc, writer, _ := newTestService(t)
	ctx := context.Background()
	base := time.Now().UTC()

	// Mori: 1 done + 1 awaiting_approval
	writeRootSpan(t, writer, "run_mori_1", "agent_mori", span.StateDone, base)
	writeRootSpan(t, writer, "run_mori_2", "agent_mori", span.StateAwaitingApproval, base.Add(time.Millisecond))
	// Add an extra intermediate span for run_mori_2 — must NOT inflate the count.
	writeRootSpan(t, writer, "run_mori_2", "agent_mori", span.StatePolicyCheck, base)
	// Sage: 1 done + 1 failed
	writeRootSpan(t, writer, "run_sage_1", "agent_sage", span.StateDone, base.Add(2*time.Millisecond))
	writeRootSpan(t, writer, "run_sage_2", "agent_sage", span.StateFailed, base.Add(3*time.Millisecond))

	agents := svc.ListAgents(ctx)
	got := map[string]RunStats{}
	for _, a := range agents {
		got[a.AgentID] = a.Runs
	}

	mori := got["agent_mori"]
	if mori.Total != 2 || mori.Done != 1 || mori.AwaitingApproval != 1 {
		t.Fatalf("mori: %+v want total=2 done=1 awaiting=1", mori)
	}
	if mori.Failed != 0 || mori.InProgress != 0 {
		t.Fatalf("mori: unwanted buckets non-zero: %+v", mori)
	}

	sage := got["agent_sage"]
	if sage.Total != 2 || sage.Done != 1 || sage.Failed != 1 {
		t.Fatalf("sage: %+v want total=2 done=1 failed=1", sage)
	}
	if sage.AwaitingApproval != 0 {
		t.Fatalf("sage: should have 0 awaiting_approval, got %+v", sage)
	}
}

// 4. WriteMemory must always produce State=active. LLM self-writes cannot
// skip ahead in the lifecycle — that path is owned by a separate pipeline.
func TestWriteMemoryForcesActive(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	// Even if a malicious caller tries to inject a different state in the
	// request, the service layer is the gate.
	rec, err := svc.WriteMemory(ctx, "agent_mori", "agent_mori", "Mori saw X happen 4 times", "run_01J4K0")
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if rec.State != memory.StateActive {
		t.Fatalf("state must be active, got %q", rec.State)
	}
	if rec.AgentID != "agent_mori" {
		t.Fatalf("agent_id must be mori, got %q", rec.AgentID)
	}
	if !strings.HasPrefix(rec.ID, "mem_") {
		t.Fatalf("id must be mem_*, got %q", rec.ID)
	}
	// And it must be visible via GetMemory.
	all := svc.GetMemory(ctx, "agent_mori")
	if len(all) != 1 || all[0].ID != rec.ID {
		t.Fatalf("GetMemory did not return the freshly written record: %+v", all)
	}
}

// 5. Cross-agent write must be rejected. Mori must NOT be able to write
// into Sage's bucket, and vice versa, even by passing the right id.
func TestWriteMemoryRejectsCrossAgent(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	// Mori tries to write into Sage's bucket: forbidden.
	if _, err := svc.WriteMemory(ctx, "agent_mori", "agent_sage", "hostile", "run_x"); err != ErrForbiddenWrite {
		t.Fatalf("expected ErrForbiddenWrite, got %v", err)
	}
	// Empty content: rejected with ErrEmptyMemory.
	if _, err := svc.WriteMemory(ctx, "agent_mori", "agent_mori", "", "run_x"); err != ErrEmptyMemory {
		t.Fatalf("expected ErrEmptyMemory, got %v", err)
	}
	// Empty caller / target: forbidden.
	if _, err := svc.WriteMemory(ctx, "", "agent_mori", "x", "run_x"); err != ErrForbiddenWrite {
		t.Fatalf("empty caller should be ErrForbiddenWrite, got %v", err)
	}
	// Sage's bucket must remain empty.
	if got := svc.GetMemory(ctx, "agent_sage"); len(got) != 0 {
		t.Fatalf("sage bucket should be empty, got %d records", len(got))
	}
}

// span.State must classify halted vs terminal correctly so run_count
// can bucket awaiting_approval separately from done.
func TestStateClassification(t *testing.T) {
	if !span.StateDone.IsTerminal() {
		t.Fatal("done must be terminal")
	}
	if !span.StateFailed.IsTerminal() {
		t.Fatal("failed must be terminal")
	}
	if span.StateAwaitingApproval.IsTerminal() {
		t.Fatal("awaiting_approval is NOT terminal — humans can still approve")
	}
	if !span.StateAwaitingApproval.IsHalted() {
		t.Fatal("awaiting_approval must be halted")
	}
	if !span.StateDone.IsHalted() || !span.StateFailed.IsHalted() {
		t.Fatal("done/failed must be halted")
	}
	if !span.StateDone.IsSuccess() {
		t.Fatal("done must be success")
	}
	if span.StateFailed.IsSuccess() || span.StateAwaitingApproval.IsSuccess() {
		t.Fatal("only done is success")
	}
}
