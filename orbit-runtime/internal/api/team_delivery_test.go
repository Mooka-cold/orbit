package api

import (
	"encoding/json"
	"testing"

	"orbit-runtime/internal/work"
)

func readyDeliveryFixture() *work.Run {
	input := json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","delivery_prepared":true,"acceptance":["满足验收"]}`)
	report := `{"orbit_delivery":{"verdict":"passed","summary":"实际验证通过","acceptance":[{"criterion":"满足验收","result":"passed","evidence":"sh tests.sh exit 0"}]}}`
	output, _ := json.Marshal(map[string]any{"engine_response": report, "evidence": map[string]any{"turn_status": "completed", "commands": []map[string]any{{"command": "sh tests.sh", "exit_code": 0}}}})
	return &work.Run{State: work.RunAwaitingApproval, Input: input, Steps: []work.StepRun{
		{Kind: work.StepAgent, Role: "implement", AgentID: "dev", SessionID: "dev_thread", State: "completed"},
		{Kind: work.StepAgent, Role: "test", AgentID: "test", SessionID: "test_thread", State: "completed", Output: output},
		{Kind: work.StepAgent, Role: "review", AgentID: "review", SessionID: "review_thread", State: "completed", Output: output},
	}}
}

func TestDeliveryAcceptanceRequiresIndependentVerifiedStages(t *testing.T) {
	if !deliveryReady(readyDeliveryFixture()) {
		t.Fatal("valid delivery rejected")
	}
	for _, name := range []string{"failed_stage", "pending_review", "missing_review", "shared_agent", "shared_session", "fake_verdict", "missing_preparation", "changed_acceptance"} {
		t.Run(name, func(t *testing.T) {
			run := readyDeliveryFixture()
			switch name {
			case "failed_stage":
				run.Steps[1].State = "failed"
			case "pending_review":
				run.Steps[2].State = "pending"
			case "missing_review":
				run.Steps = run.Steps[:2]
			case "shared_agent":
				run.Steps[2].AgentID = run.Steps[0].AgentID
			case "shared_session":
				run.Steps[2].SessionID = run.Steps[0].SessionID
			case "fake_verdict":
				run.Steps[1].Output = json.RawMessage(`{"verdict":{"verdict":"passed"}}`)
			case "missing_preparation":
				run.Input = json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","acceptance":["满足验收"]}`)
			case "changed_acceptance":
				run.Input = json.RawMessage(`{"delivery_schema":"orbit.delivery/v1","delivery_prepared":true,"acceptance":["另一个标准"]}`)
			}
			if deliveryReady(run) {
				t.Fatal("unverified delivery accepted")
			}
		})
	}
}

func TestAcceptanceRequiresExplicitBoundedCriteria(t *testing.T) {
	if _, err := normalizeAcceptance([]string{" ", ""}); err == nil {
		t.Fatal("empty criteria accepted")
	}
	got, err := normalizeAcceptance([]string{" 测试通过 ", "测试通过", "安全引用路径"})
	if err != nil || len(got) != 2 {
		t.Fatalf("criteria normalization: %v %v", got, err)
	}
}
