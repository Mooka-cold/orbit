// Package span defines the canonical Span type shared across kernel, checkpoint, audit.
package span

import (
	"encoding/json"
	"time"
)

type State string

const (
	StateCreated          State = "created"
	StateContextReady     State = "context_ready"
	StatePolicyCheck      State = "policy_check"
	StateAwaitingApproval State = "awaiting_approval"
	StateToolExecuting    State = "tool_executing"
	StatePersistingState  State = "persisting_state"
	StateDone             State = "done"
	StateFailed           State = "failed"
)

// IsTerminal is the kernel-internal "cannot move forward under any circumstance"
// predicate. awaiting_approval is NOT terminal here: the state machine
// recognizes that a human approval can transition it onward to tool_executing.
// Callers that care about "the run is not progressing right now" should use
// IsHalted instead.
func (s State) IsTerminal() bool {
	return s == StateDone || s == StateFailed
}

// IsHalted returns true for states from which the kernel will not advance
// without an external signal. This includes awaiting_approval (waiting on
// human approval) plus the kernel-internal terminals (done, failed).
// Use this for run counts and progress dashboards.
func (s State) IsHalted() bool {
	return s == StateDone || s == StateFailed || s == StateAwaitingApproval
}

// IsSuccess is true only for the successful end state.
func (s State) IsSuccess() bool { return s == StateDone }

// Span is the atomic unit of work in the runtime.
// Every state transition must produce a Span with monotonic timestamps.
//
// UpdatedAt is the wall-clock timestamp of the most recent kernel activity
// on this span (every state transition, every policy lookup, every tool
// call). For an in-flight run it advances as the state machine progresses;
// for a halted run it is the moment the run stopped. UI uses it to render
// "alive for Xs" heartbeats and to detect stale in-flight spans.
type Span struct {
	ID               string          `json:"id"`
	RunID            string          `json:"run_id"`
	ParentSpanID     *string         `json:"parent_span_id,omitempty"`
	Kind             string          `json:"kind"`
	State            State           `json:"state"`
	Input            json.RawMessage `json:"input"`
	Output           json.RawMessage `json:"output,omitempty"`
	PolicyDecisionID *string         `json:"policy_decision_id,omitempty"`
	ToolCallID       *string         `json:"tool_call_id,omitempty"`
	StartedAt        time.Time       `json:"started_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	FinishedAt       *time.Time      `json:"finished_at,omitempty"`
	LatencyMS        *int            `json:"latency_ms,omitempty"`
	Error            string          `json:"error,omitempty"`
}

// AllStates returns the canonical list of states for validation/testing.
func AllStates() []State {
	return []State{
		StateCreated, StateContextReady, StatePolicyCheck,
		StateAwaitingApproval, StateToolExecuting, StatePersistingState,
		StateDone, StateFailed,
	}
}
