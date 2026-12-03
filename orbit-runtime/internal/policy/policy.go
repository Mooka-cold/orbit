// Package policy evaluates an Intent against a rule set and returns a Decision.
// Phase 0 ships a DefaultEngine (in-memory ruleset). Phase 1+ swaps in Cedar
// behind the same Engine interface.
package policy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"orbit-runtime/internal/intent"
)

const BundleVersion = "pb_phase0_default_v1"

type Decision string

const (
	DecisionAllow           Decision = "allow"
	DecisionDeny            Decision = "deny"
	DecisionRequireApproval Decision = "require_approval"
)

type Result struct {
	ID            string
	Decision      Decision
	Reason        string
	MatchedRules  []string
	BundleVersion string
	DecidedAt     time.Time
}

type Engine interface {
	Evaluate(ctx context.Context, in *intent.Intent) (*Result, error)
}

// DefaultEngine is a hand-written rule set. Each rule is a pure function over Intent.
// Rules are evaluated in order; first match wins. If no rule matches, deny.
type DefaultEngine struct{}

func NewDefault() *DefaultEngine { return &DefaultEngine{} }

func (e *DefaultEngine) Evaluate(ctx context.Context, in *intent.Intent) (*Result, error) {
	rules := []rule{
		ruleMaxCalls,
		ruleToolInvocation,
		ruleDataQuery,
		ruleMemoryOp,
		ruleExternalAction,
		ruleDefault,
	}
	for _, r := range rules {
		d, ok := r(in)
		if !ok {
			continue
		}
		return &Result{
			ID:            newDecisionID(),
			Decision:      d.Decision,
			Reason:        d.Reason,
			MatchedRules:  []string{d.Name},
			BundleVersion: BundleVersion,
			DecidedAt:     time.Now().UTC(),
		}, nil
	}
	return nil, fmt.Errorf("policy: no rule matched (invariant: ruleDefault must always match)")
}

// rule is a pure function over Intent. First match wins; no match = default deny.
type rule func(in *intent.Intent) (DecisionResult, bool)

type DecisionResult struct {
	Decision Decision
	Reason   string
	Name     string
}

// ruleMaxCalls: defensive rate-limit guard. >5 calls per run = deny.
func ruleMaxCalls(in *intent.Intent) (DecisionResult, bool) {
	if in.MaxCalls() > 5 {
		return DecisionResult{
			Decision: DecisionDeny,
			Reason:   fmt.Sprintf("max_calls=%d exceeds safeguard threshold 5", in.MaxCalls()),
			Name:     "max_calls_safeguard",
		}, true
	}
	return DecisionResult{}, false
}

// ruleToolInvocation: tool calls must be read_only in Phase 0.
// Phase 1 will expand to per-tool side-effect rules.
func ruleToolInvocation(in *intent.Intent) (DecisionResult, bool) {
	if in.Kind != "tool_invocation" {
		return DecisionResult{}, false
	}
	if !in.ReadOnly() {
		return DecisionResult{
			Decision: DecisionDeny,
			Reason:   "tool_invocation requires constraints.read_only=true in Phase 0",
			Name:     "tool_invocation_readonly",
		}, true
	}
	return DecisionResult{
		Decision: DecisionAllow,
		Reason:   "read_only tool invocation allowed",
		Name:     "tool_invocation_allow",
	}, true
}

// ruleDataQuery: data warehouse queries always require human approval in Phase 0.
func ruleDataQuery(in *intent.Intent) (DecisionResult, bool) {
	if in.Kind != "data_query" {
		return DecisionResult{}, false
	}
	return DecisionResult{
		Decision: DecisionRequireApproval,
		Reason:   "data_query requires human approval (Phase 0: no auto-approval path)",
		Name:     "data_query_approval",
	}, true
}

// ruleMemoryOp: memory ops on the active store are allowed if read-only intent.
func ruleMemoryOp(in *intent.Intent) (DecisionResult, bool) {
	if in.Kind != "memory_op" {
		return DecisionResult{}, false
	}
	return DecisionResult{
		Decision: DecisionAllow,
		Reason:   "memory_op in active store (Phase 0: no erase path wired)",
		Name:     "memory_op_allow",
	}, true
}

// ruleExternalAction: external_action (e.g. send email, post webhook) always requires approval.
func ruleExternalAction(in *intent.Intent) (DecisionResult, bool) {
	if in.Kind != "external_action" {
		return DecisionResult{}, false
	}
	return DecisionResult{
		Decision: DecisionRequireApproval,
		Reason:   "external_action requires human approval (irreversible side effect)",
		Name:     "external_action_approval",
	}, true
}

// ruleDefault: catch-all deny. Should never be reached in practice.
func ruleDefault(in *intent.Intent) (DecisionResult, bool) {
	return DecisionResult{
		Decision: DecisionDeny,
		Reason:   fmt.Sprintf("no explicit rule for kind=%s", in.Kind),
		Name:     "default_deny",
	}, true
}

func newDecisionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "pd_" + hex.EncodeToString(b[:])
}
