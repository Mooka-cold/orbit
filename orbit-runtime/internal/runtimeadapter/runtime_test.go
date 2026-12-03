package runtimeadapter

import (
	"context"
	"errors"
	"testing"
)

type fakeAdapter struct {
	descriptor Descriptor
	called     int
	err        error
}

func (f *fakeAdapter) Descriptor(context.Context, string, string) Descriptor { return f.descriptor }
func (f *fakeAdapter) Execute(context.Context, ExecuteRequest) (*ExecuteResult, error) {
	f.called++
	if f.err != nil {
		return nil, f.err
	}
	return &ExecuteResult{Engine: f.descriptor.ID}, nil
}

func TestRouteUsesFallbackOnlyBeforeExecution(t *testing.T) {
	registry := NewRegistry()
	primary := &fakeAdapter{descriptor: Descriptor{ID: EngineCodex, State: StateDegraded, Capabilities: codingCapabilities(), LastError: "offline"}}
	fallback := &fakeAdapter{descriptor: Descriptor{ID: EngineClaudeCode, State: StateReady, Capabilities: codingCapabilities()}}
	if err := registry.Register(primary); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(fallback); err != nil {
		t.Fatal(err)
	}
	result, decision, err := registry.Execute(context.Background(), RouteRequest{Preferred: EngineCodex, Fallback: []string{EngineClaudeCode}, RequiredCoding: true}, ExecuteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Engine != EngineClaudeCode || decision.Selected != EngineClaudeCode {
		t.Fatalf("unexpected route: %#v %#v", result, decision)
	}
	if primary.called != 0 || fallback.called != 1 {
		t.Fatalf("unexpected calls: primary=%d fallback=%d", primary.called, fallback.called)
	}
}

func TestExecuteDoesNotFallbackAfterRuntimeStarts(t *testing.T) {
	registry := NewRegistry()
	primary := &fakeAdapter{descriptor: Descriptor{ID: EngineCodex, State: StateReady, Capabilities: codingCapabilities()}, err: errors.New("turn failed after file write")}
	fallback := &fakeAdapter{descriptor: Descriptor{ID: EngineClaudeCode, State: StateReady, Capabilities: codingCapabilities()}}
	_ = registry.Register(primary)
	_ = registry.Register(fallback)
	_, decision, err := registry.Execute(context.Background(), RouteRequest{Preferred: EngineCodex, Fallback: []string{EngineClaudeCode}, RequiredCoding: true}, ExecuteRequest{})
	if err == nil || decision.Selected != EngineCodex {
		t.Fatalf("expected primary execution failure, got %v %#v", err, decision)
	}
	if primary.called != 1 || fallback.called != 0 {
		t.Fatalf("unsafe fallback occurred: primary=%d fallback=%d", primary.called, fallback.called)
	}
}
