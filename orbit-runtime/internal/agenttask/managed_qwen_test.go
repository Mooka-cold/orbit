package agenttask

import (
	"context"
	"errors"
	"testing"
)

func TestManagedQwenPlannerFailsClosedWithoutCredential(t *testing.T) {
	want := errors.New("credential is not configured")
	planner := NewManagedQwenPlanner(func(context.Context) (ManagedQwenCredential, error) {
		return ManagedQwenCredential{}, want
	})
	if _, err := planner.Plan(context.Background(), "plan"); !errors.Is(err, want) {
		t.Fatalf("expected resolver error, got %v", err)
	}
	if planner.Name() != "qwen-managed" {
		t.Fatalf("unexpected planner name %q", planner.Name())
	}
}
