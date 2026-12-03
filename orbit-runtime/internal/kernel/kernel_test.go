package kernel

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/intent"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
)

// TestTransitionsExhaustive asserts the canonical transition table.
// Phase 0 invariant: any DB mutation that bypasses this table is a bug.
func TestTransitionsExhaustive(t *testing.T) {
	want := map[span.State][]span.State{
		span.StateCreated:          {span.StateContextReady, span.StateFailed},
		span.StateContextReady:     {span.StatePolicyCheck, span.StateFailed},
		span.StatePolicyCheck:      {span.StateAwaitingApproval, span.StateToolExecuting, span.StateFailed},
		span.StateAwaitingApproval: {span.StateToolExecuting, span.StateFailed},
		span.StateToolExecuting:    {span.StatePersistingState, span.StateFailed},
		span.StatePersistingState:  {span.StateDone, span.StateFailed},
		span.StateDone:             {},
		span.StateFailed:           {},
	}
	for from, tos := range want {
		got, ok := transitions[from]
		if !ok {
			t.Fatalf("missing transitions for state %s", from)
		}
		if !equalStates(got, tos) {
			t.Errorf("state %s: want %v, got %v", from, tos, got)
		}
	}
	for _, s := range span.AllStates() {
		if _, ok := transitions[s]; !ok {
			t.Errorf("state %s missing from transitions table", s)
		}
		if s.IsTerminal() && len(transitions[s]) != 0 {
			t.Errorf("terminal state %s has outgoing transitions", s)
		}
	}
}

func equalStates(a, b []span.State) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[span.State]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, v := range seen {
		if v != 0 {
			return false
		}
	}
	return true
}

func TestKernelHappyPath(t *testing.T) {
	k := newTestKernel(t, true)
	in := newHelloIntent()
	root, err := k.Run(context.Background(), in)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if root.State != span.StateDone {
		t.Fatalf("want done, got %s (err=%s)", root.State, root.Error)
	}
	if root.PolicyDecisionID == nil {
		t.Error("expected policy decision id on terminal span")
	}
	if root.ToolCallID == nil {
		t.Error("expected tool call id on terminal span")
	}
}

func TestKernelDenyPath(t *testing.T) {
	k := newTestKernel(t, true)
	in := newHelloIntent()
	f := false
	in.Constraints.ReadOnly = &f
	_, err := k.Run(context.Background(), in)
	if err == nil {
		t.Fatal("expected deny error, got nil")
	}
}

func TestKernelAwaitingApprovalBlocks(t *testing.T) {
	k := newTestKernel(t, false) // autoApprove=false
	in := newDataQueryIntent()
	root, err := k.Run(context.Background(), in)
	if err != nil {
		t.Fatalf("kernel should park, not error: %v", err)
	}
	if root.State != span.StateAwaitingApproval {
		t.Fatalf("expected park at awaiting_approval, got %s (error=%q)", root.State, root.Error)
	}
	if root.PolicyDecisionID == nil {
		t.Fatal("expected policy decision id on halted span")
	}
	// UpdatedAt must be set on the parked span.
	if root.UpdatedAt.IsZero() {
		t.Fatal("UpdatedAt must be set on a halted run")
	}
	if !root.UpdatedAt.After(root.StartedAt) && !root.UpdatedAt.Equal(root.StartedAt) {
		t.Fatalf("UpdatedAt (%s) must be >= StartedAt (%s)", root.UpdatedAt, root.StartedAt)
	}
}

// TestUpdatedAtAdvances: a happy-path run walks through several states.
// UpdatedAt must move forward on every transition, and the final UpdatedAt
// must be >= StartedAt. This is the heartbeat contract the UI depends on.
func TestUpdatedAtAdvances(t *testing.T) {
	k := newTestKernel(t, true) // autoApprove so we hit done
	in := newHelloIntent()
	root, err := k.Run(context.Background(), in)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if root.State != span.StateDone {
		t.Fatalf("expected done, got %s", root.State)
	}
	if root.UpdatedAt.IsZero() {
		t.Fatal("UpdatedAt must be non-zero on done span")
	}
	if root.UpdatedAt.Before(root.StartedAt) {
		t.Fatalf("UpdatedAt %s < StartedAt %s", root.UpdatedAt, root.StartedAt)
	}
}

// --- helpers ---

func newTestKernel(t *testing.T, autoApprove bool) *Kernel {
	t.Helper()
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	gw := skill.NewGateway()
	gw.Register(skill.NewHTTPFetchSkill())
	return New(log, policy.NewDefault(), gw, checkpoint.NewMemoryStore(), NewMemorySpanWriter(), autoApprove)
}

func newHelloIntent() *intent.Intent {
	one := 1
	ttl := 60
	raw := []byte(`{
		"intent_id":"i_00000000000000000000000000",
		"kind":"tool_invocation",
		"actor":{"agent_id":"test","agent_version":"v1"},
		"target":{"kind":"tool_invocation","tool":"http.fetch","input":{"url":"https://example.com"}},
		"context":{"run_id":"r1","workspace_id":"w1","tenant_id":"t1"},
		"constraints":{"read_only":true,"max_calls":1,"credential_ttl_s":60,"non_transferable":true}
	}`)
	in, err := intent.Validate(raw)
	if err != nil {
		panic(err)
	}
	_ = one
	_ = ttl
	return in
}

func newDataQueryIntent() *intent.Intent {
	raw := []byte(`{
		"intent_id":"i_00000000000000000000000002",
		"kind":"data_query",
		"actor":{"agent_id":"test","agent_version":"v1"},
		"target":{"kind":"data_query","datasource":"dw","query":"SELECT 1","params":{}},
		"context":{"run_id":"r2","workspace_id":"w1","tenant_id":"t1"},
		"constraints":{"read_only":true,"max_calls":1,"credential_ttl_s":60,"non_transferable":true}
	}`)
	in, err := intent.Validate(raw)
	if err != nil {
		panic(err)
	}
	return in
}
