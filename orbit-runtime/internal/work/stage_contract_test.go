package work

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRecoveryDispatchAddsStageScopeWithoutChangingFrozenInput(t *testing.T) {
	for _, role := range []string{"implement", "test", "review"} {
		t.Run(role, func(t *testing.T) {
			input := json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","acceptance":["tests and later review must pass"]}`)
			run := &Run{ID: "run", TenantID: "tenant", Input: input, Steps: []StepRun{{ID: "step", Role: role, Attempt: 2}}}
			request := agentRequest(run, StepDefinition{Role: role, Instructions: "old whole-pipeline wording", Config: map[string]any{"evidence_gate": true}}, 0)
			if !strings.Contains(request.Instructions, "ONLY your current role") || !strings.Contains(string(request.Context), "stage_contract") || !strings.Contains(string(request.Context), "final_acceptance_owner") {
				t.Fatalf("missing scoped recovery contract: %+v", request)
			}
			if string(run.Input) != string(input) {
				t.Fatal("rewrote immutable acceptance")
			}
			if role == "test" && !strings.Contains(request.Instructions, "Later code review is NOT your responsibility") {
				t.Fatal("test still waits on future review")
			}
			if role == "review" && !strings.Contains(request.Instructions, "preceding test report and native execution evidence") {
				t.Fatal("review ignores actual test proof")
			}
		})
	}
}

func TestStageContractDoesNotChangeNonDeliveryWork(t *testing.T) {
	r := &Run{ID: "run", Input: json.RawMessage(`{}`), Steps: []StepRun{{ID: "step"}}}
	request := agentRequest(r, StepDefinition{Role: "test", Instructions: "original"}, 0)
	if request.Instructions != "original" || strings.Contains(string(request.Context), "stage_contract") {
		t.Fatal("changed unrelated work")
	}
}
