package work

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestEvidenceReferencesSeparateTraceInsteadOfEmbeddingIt(t *testing.T) {
	s, r := deliveryRun(t, []StepDefinition{{ID: "implement", Name: "Implement", Kind: StepAgent, Role: "implement"}})
	manager := NewManager(s)
	manager.UseAgentExecutor(agentExecutorFunc(func(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error) {
		result := passingResult("native")
		result.Trace = json.RawMessage(`{"schema":"orbit.native-trace/v1","total_events":2000,"retained_events":20,"omitted_events":1980,"truncated":true,"events":[{"method":"item/agentMessage/delta","params":{"delta":"PRIVATE_STREAM_MARKER"}}]}`)
		return result, nil
	}))
	manager.Execute(context.Background(), "tenant", r.ID)
	saved, err := s.Run("tenant", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	output := saved.Steps[0].Output
	if strings.Contains(string(output), "PRIVATE_STREAM_MARKER") || strings.Contains(string(output), `"engine_trace"`) {
		t.Fatal("raw stream embedded in evidence")
	}
	var value struct {
		TraceID string `json:"trace_artifact_id"`
		Summary struct {
			Truncated bool `json:"truncated"`
		} `json:"trace_summary"`
	}
	if err := json.Unmarshal(output, &value); err != nil || value.TraceID == "" || !value.Summary.Truncated {
		t.Fatalf("missing reference/completeness: %s", output)
	}
	found := false
	for _, artifact := range saved.Artifacts {
		if artifact.ID == value.TraceID {
			found = strings.HasSuffix(artifact.Name, "native-trace.json") && artifact.Size > 0
		}
	}
	if !found {
		t.Fatal("trace reference does not resolve to an archived artifact")
	}
	handoff := compactHandoffOutput(output)
	if strings.Contains(string(handoff), "PRIVATE_STREAM_MARKER") || !strings.Contains(string(handoff), value.TraceID) {
		t.Fatal("handoff leaks stream or omits reference")
	}
}
