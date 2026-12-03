// Package kernel is the state machine that drives a single Run through its
// canonical lifecycle. State transitions are the only legal way to advance;
// any DB-level mutation that bypasses the transition table is a bug.
//
// Lifecycle:
//
//	created → context_ready → policy_check → (awaiting_approval | tool_executing) →
//	persisting_state → done
//
//	Any state can transition to failed on error.
package kernel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/intent"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
)

// transitions is the SINGLE SOURCE OF TRUTH for legal state moves.
// Tests must exhaustively cover this table.
var transitions = map[span.State][]span.State{
	span.StateCreated:          {span.StateContextReady, span.StateFailed},
	span.StateContextReady:     {span.StatePolicyCheck, span.StateFailed},
	span.StatePolicyCheck:      {span.StateAwaitingApproval, span.StateToolExecuting, span.StateFailed},
	span.StateAwaitingApproval: {span.StateToolExecuting, span.StateFailed},
	span.StateToolExecuting:    {span.StatePersistingState, span.StateFailed},
	span.StatePersistingState:  {span.StateDone, span.StateFailed},
	span.StateDone:             {},
	span.StateFailed:           {},
}

// SpanWriter persists Span state across transitions.
type SpanWriter interface {
	Write(ctx context.Context, sp *span.Span) error
	Update(ctx context.Context, sp *span.Span) error
	Get(ctx context.Context, id string) (*span.Span, error)
}

// MemorySpanWriter is the Phase 0 in-memory implementation.
type MemorySpanWriter struct {
	mu    sync.RWMutex
	spans map[string]*span.Span
}

func NewMemorySpanWriter() *MemorySpanWriter {
	return &MemorySpanWriter{spans: map[string]*span.Span{}}
}

func (w *MemorySpanWriter) Write(ctx context.Context, sp *span.Span) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	clone := *sp
	w.spans[sp.ID] = &clone
	return nil
}

func (w *MemorySpanWriter) Update(ctx context.Context, sp *span.Span) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	clone := *sp
	w.spans[sp.ID] = &clone
	return nil
}

func (w *MemorySpanWriter) Get(ctx context.Context, id string) (*span.Span, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	sp, ok := w.spans[id]
	if !ok {
		return nil, fmt.Errorf("kernel: span %s not found", id)
	}
	clone := *sp
	return &clone, nil
}

// All returns all spans for a given run, sorted by StartedAt.
// If runID is empty, returns ALL spans across all runs.
func (w *MemorySpanWriter) All(ctx context.Context, runID string) []*span.Span {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := []*span.Span{}
	for _, sp := range w.spans {
		if runID == "" || sp.RunID == runID {
			clone := *sp
			out = append(out, &clone)
		}
	}
	return out
}

// Kernel drives the state machine.
type Kernel struct {
	log         *slog.Logger
	policy      policy.Engine
	gateway     *skill.Gateway
	checkpoint  checkpoint.Store
	writes      SpanWriter
	autoApprove bool
}

func New(log *slog.Logger, pol policy.Engine, gw *skill.Gateway,
	cp checkpoint.Store, w SpanWriter, autoApprove bool) *Kernel {
	return &Kernel{
		log: log, policy: pol, gateway: gw,
		checkpoint: cp, writes: w, autoApprove: autoApprove,
	}
}

// Run executes the full state machine for one Intent and returns the final root span.
// All intermediate spans are persisted via SpanWriter.
func (k *Kernel) Run(ctx context.Context, in *intent.Intent) (*span.Span, error) {
	// 1. Create root span
	now := time.Now().UTC()
	root := &span.Span{
		ID:        newSpanID(),
		RunID:     in.Context.RunID,
		Kind:      "intent",
		State:     span.StateCreated,
		Input:     mustJSON(in),
		StartedAt: now,
		UpdatedAt: now,
	}
	if err := k.writes.Write(ctx, root); err != nil {
		return nil, fmt.Errorf("kernel: write root: %w", err)
	}

	// 2. Drive the state machine
	current := root
	for {
		if current.State.IsTerminal() {
			return current, nil
		}
		// awaiting_approval is a true halt: the kernel does not auto-progress.
		// The run is parked here until an external signal (human approval or
		// the Phase-1 /api/runs/{id}/approve endpoint) advances it. We do NOT
		// mark it as failed — that was the previous bug which made the run
		// counter lie about its true state.
		if current.State == span.StateAwaitingApproval {
			return current, nil
		}
		next, err := k.executeStep(ctx, current, in)
		if err != nil {
			return current, k.markFailed(ctx, current, err)
		}
		if next == current.State {
			return current, fmt.Errorf("kernel: step produced no transition from %s", current.State)
		}
		if err := k.transition(ctx, current, next); err != nil {
			return current, err
		}
		if next.IsTerminal() {
			return current, nil
		}
	}
}

func (k *Kernel) executeStep(ctx context.Context, sp *span.Span, in *intent.Intent) (span.State, error) {
	switch sp.State {
	case span.StateCreated:
		return span.StateContextReady, nil

	case span.StateContextReady:
		// Phase 0: context is implicit (in.Intent.Context). Phase 1 loads real context.
		sp.Output = mustJSON(map[string]string{
			"context_loaded": "implicit_phase0",
			"workspace":      in.Context.WorkspaceID,
			"tenant":         in.Context.TenantID,
		})
		return span.StatePolicyCheck, nil

	case span.StatePolicyCheck:
		decision, err := k.policy.Evaluate(ctx, in)
		if err != nil {
			return span.StateFailed, fmt.Errorf("policy-eval: %w", err)
		}
		id := decision.ID
		sp.PolicyDecisionID = &id
		sp.Output = mustJSON(decision)
		switch decision.Decision {
		case policy.DecisionAllow:
			k.log.Info("policy.allow",
				"intent_id", in.IntentID,
				"rule", decision.MatchedRules,
				"reason", decision.Reason)
			return span.StateToolExecuting, nil
		case policy.DecisionRequireApproval:
			if k.autoApprove {
				k.log.Warn("policy.auto_approve",
					"intent_id", in.IntentID,
					"rule", decision.MatchedRules,
					"reason", decision.Reason)
				return span.StateToolExecuting, nil
			}
			return span.StateAwaitingApproval, nil
		case policy.DecisionDeny:
			return span.StateFailed, fmt.Errorf("policy-deny: %s", decision.Reason)
		}
		return span.StateFailed, fmt.Errorf("policy: unknown decision %q", decision.Decision)

	// StateAwaitingApproval is UNREACHABLE from executeStep.
	// Kernel.Run parks here (see "awaiting_approval is a true halt" comment
	// in Run) and never calls back into executeStep. The only valid next
	// move is an external trigger — Phase 1 will add /api/runs/{id}/approve
	// which transitions this state directly via the transitions table.
	//
	// If this case ever fires, either:
	//   (a) someone added a new code path that bypasses Run's halt check, or
	//   (b) someone broke the transitions table by removing the external
	//       triggers.
	// Both are state-machine bugs. Panic loud, not silent.
	case span.StateAwaitingApproval:
		panic(fmt.Sprintf("kernel: executeStep called with StateAwaitingApproval — this is a state-machine bug. RunID=%s", sp.RunID))

	case span.StateToolExecuting:
		result, err := k.gateway.Invoke(ctx, in)
		if err != nil {
			return span.StateFailed, fmt.Errorf("tool-invoke: %w", err)
		}
		tcID := result.CallID
		sp.ToolCallID = &tcID
		sp.Output = result.Output
		return span.StatePersistingState, nil

	case span.StatePersistingState:
		cpID := fmt.Sprintf("cp_%s_%s", sp.RunID, sp.ID)
		if err := k.checkpoint.Save(ctx, cpID, sp); err != nil {
			return span.StateFailed, fmt.Errorf("checkpoint-save: %w", err)
		}
		sp.Output = mustJSON(map[string]string{"checkpoint_id": cpID})
		return span.StateDone, nil
	}
	return span.StateFailed, fmt.Errorf("kernel: unhandled state %s", sp.State)
}

func (k *Kernel) transition(ctx context.Context, sp *span.Span, target span.State) error {
	allowed, ok := transitions[sp.State]
	if !ok {
		return fmt.Errorf("kernel: unknown current state %s", sp.State)
	}
	for _, s := range allowed {
		if s == target {
			now := time.Now().UTC()
			sp.State = target
			sp.UpdatedAt = now
			sp.FinishedAt = &now
			latency := int(now.Sub(sp.StartedAt).Milliseconds())
			sp.LatencyMS = &latency
			return k.writes.Update(ctx, sp)
		}
	}
	return fmt.Errorf("kernel: illegal transition %s → %s", sp.State, target)
}

func (k *Kernel) markFailed(ctx context.Context, sp *span.Span, cause error) error {
	sp.State = span.StateFailed
	sp.Error = cause.Error()
	now := time.Now().UTC()
	sp.UpdatedAt = now
	sp.FinishedAt = &now
	latency := int(now.Sub(sp.StartedAt).Milliseconds())
	sp.LatencyMS = &latency
	if err := k.writes.Update(ctx, sp); err != nil {
		return fmt.Errorf("kernel: mark-failed update: %w (cause: %v)", err, cause)
	}
	return cause
}

// MustReport returns the full trace for a run as a slice of spans.
func (k *Kernel) MustReport(ctx context.Context, w SpanWriter, runID string) []*span.Span {
	if mw, ok := w.(*MemorySpanWriter); ok {
		return mw.All(ctx, runID)
	}
	return nil
}

func newSpanID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "sp_" + hex.EncodeToString(b[:])
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("kernel: marshal: %v", err))
	}
	return b
}
