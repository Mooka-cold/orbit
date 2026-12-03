package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// DeliveryVerdict is an explicit acceptance decision, separate from the
// runtime turn status. A completed model turn is not proof that tests passed.
type DeliveryVerdict struct {
	Findings   []DeliveryFinding  `json:"findings,omitempty"`
	Verdict    string             `json:"verdict"`
	Summary    string             `json:"summary"`
	Acceptance []AcceptanceResult `json:"acceptance,omitempty"`
}

type AcceptanceResult struct {
	Criterion string `json:"criterion"`
	Result    string `json:"result"`
	Evidence  string `json:"evidence"`
}

func agentRequest(r *Run, d StepDefinition, idx int) AgentExecutionRequest {
	step := &r.Steps[idx]
	agentID := step.AgentID
	if agentID == "" {
		agentID = d.AgentID
	}
	if agentID == "" {
		agentID = r.OwnerAgentID
	}
	completed := make([]StepRun, 0, idx)
	for _, previous := range r.Steps[:idx] {
		if previous.State == "completed" {
			// Handoff carries conclusions and evidence references, never another
			// role's full prompt/native token stream or recursively nested inputs.
			previous.Input = nil
			previous.Output = compactHandoffOutput(previous.Output)
			completed = append(completed, previous)
		}
	}
	contextData := map[string]any{"run_input": json.RawMessage(r.Input), "completed_steps": completed, "artifacts": r.Artifacts}
	if d.Role == "implement" && step.Attempt > 1 {
		for _, later := range r.Steps[idx+1:] {
			if later.Role == "test" || later.Role == "review" {
				contextData["repair_feedback_"+later.Role] = compactHandoffOutput(later.Output)
			}
		}
	}
	var delivery struct {
		Schema string `json:"delivery_schema"`
	}
	_ = json.Unmarshal(r.Input, &delivery)
	stageInstructions := ""
	if delivery.Schema == "orbit.delivery/v1" {
		stageInstructions = DeliveryStageInstructions(d.Role)
		contextData["stage_contract"] = map[string]any{"role": d.Role, "instructions": stageInstructions, "final_acceptance_owner": "orbit_control_plane_and_human"}
	}
	if step.Attempt > 1 {
		contextData["previous_attempt"] = map[string]any{"error": step.Error, "output": compactHandoffOutput(step.Output), "attempt": step.Attempt - 1, "instructions": "Inspect the current workspace and resolve the previous failure. Preserve completed work; do not blindly replay previous file writes."}
	}
	payload, _ := json.Marshal(contextData)
	instructions := d.Instructions
	if boolConfig(d.Config, "evidence_gate") || boolConfig(d.Config, "required_verdict") {
		instructions += "\nExecute and inspect the actual workspace. Finish with a fenced JSON object {\"orbit_delivery\":{\"verdict\":\"passed|failed|blocked\",\"summary\":\"evidence-based conclusion\"}}. Only use passed when the acceptance criteria are satisfied. Report failed or blocked honestly; prose alone cannot pass this gate."
	}
	// Append at dispatch, not only when publishing a Work: failed immutable v1
	// runs must receive the correction on recovery without rewriting contracts.
	if stageInstructions != "" {
		instructions += "\n\n" + stageInstructions + "\nIf reproducible code defects fail this stage, include findings in orbit_delivery: [{\"category\":\"code\",\"file\":\"relative source path\",\"summary\":\"specific defect\",\"reproduction\":\"actual command and observed result\",\"expected\":\"required behavior\"}]. Only in-scope code defects qualify for automatic repair. Infrastructure, missing permissions, policy/requirements changes must use blocked, not code findings. Developers receiving repair_feedback must fix those findings within the original scope and add regression tests; do not change acceptance criteria."
	}
	return AgentExecutionRequest{TenantID: r.TenantID, RunID: r.ID, StepID: step.ID, Attempt: step.Attempt, Role: d.Role, ReadOnly: d.ReadOnly, Engine: step.Engine, SessionID: step.SessionID, WorkspaceID: r.ID, AgentID: agentID, Objective: d.Name, Instructions: instructions, Context: payload}
}

// Each role covers the original criteria from its own responsibility. A stage
// verdict is NOT the final delivery decision: later roles and human approval
// are enforced by the control plane, not prerequisites for earlier roles.
func DeliveryStageInstructions(role string) string {
	common := "Stage-scoped acceptance contract (overrides earlier whole-delivery verdict wording): your orbit_delivery verdict judges ONLY your current role, not the entire pipeline. Include every original acceptance criterion verbatim, with evidence explaining what THIS role verified. Do not block because a later role or human has not yet acted. Do not claim their work is complete. Orbit independently requires the completed development, test and review stages before offering human acceptance. Do not invent a browser requirement: when the original criteria explicitly permit disclosure of omitted browser testing, disclose it as not executed without treating that omission alone as blocked. Genuine missing checks within your own responsibility must still block."
	switch role {
	case "implement":
		return common + " Your responsibility: implement the scoped changes, add tests and run development self-checks. Independent test/review and final human acceptance are downstream, not conditions for your stage verdict."
	case "test":
		return common + " Your responsibility: independently execute the relevant tests, type checking and production build required by the criteria; verify limits and failure cases, and report actual coverage gaps. Later code review is NOT your responsibility and must not block this stage. Use Orbit's prepared verification copy and writable build/cache directory; the delivered source remains read-only."
	case "review":
		return common + " Your responsibility: inspect the actual delivered diff for correctness, regressions, security and scope, and independently assess the preceding test report and native execution evidence. Cite and inspect that evidence rather than demanding a future reviewer or human decision. Run proportionate additional checks when needed; you need not repeat every successful build solely to produce redundant evidence. Human acceptance/merge/deployment are downstream."
	default:
		return ""
	}
}

func compactHandoffOutput(raw json.RawMessage) json.RawMessage {
	var output map[string]any
	if json.Unmarshal(raw, &output) != nil {
		return nil
	}
	delete(output, "engine_trace")
	if response, ok := output["engine_response"].(string); ok {
		runes := []rune(response)
		if len(runes) > 12000 {
			output["engine_response"] = string(runes[:12000]) + "\n[完整报告见 Artifact]"
		}
	}
	if evidence, ok := output["evidence"].(map[string]any); ok {
		if commands, ok := evidence["commands"].([]any); ok {
			if len(commands) > 30 {
				commands = commands[len(commands)-30:]
			}
			for _, item := range commands {
				if command, ok := item.(map[string]any); ok {
					if text, ok := command["output"].(string); ok {
						runes := []rune(text)
						if len(runes) > 2000 {
							command["output"] = string(runes[:2000]) + "\n[完整输出见原生证据]"
						}
					}
				}
			}
			evidence["commands"] = commands
		}
	}
	value, _ := json.Marshal(output)
	return value
}

// A committed safe checkpoint is the acknowledgement of a completed role. If
// the worker died before the final state projection, restore that projection
// instead of asking the runtime to perform the accepted work again.
func (m *Manager) restoreCommittedStage(run *Run, idx int) (bool, error) {
	recorder, ok := m.store.(ExecutionRecorder)
	if !ok {
		return false, nil
	}
	checkpoints, err := recorder.ListCheckpoints(run.TenantID, run.ID)
	if err != nil {
		return false, err
	}
	step := run.Steps[idx]
	for i := len(checkpoints) - 1; i >= 0; i-- {
		checkpoint := checkpoints[i]
		if checkpoint.StepRunID != step.ID || checkpoint.Kind != "stage_completed" || !checkpoint.SafeToResume {
			continue
		}
		var proof struct {
			Attempt int    `json:"attempt"`
			AgentID string `json:"agent_id"`
			Role    string `json:"role"`
		}
		if json.Unmarshal(checkpoint.Payload, &proof) != nil || proof.Attempt != step.Attempt || proof.AgentID != step.AgentID || proof.Role != step.Role {
			continue
		}
		_, err := m.update(run.TenantID, run.ID, func(current *Run) error {
			if current.State != RunRunning || current.Steps[idx].Attempt != step.Attempt || current.Steps[idx].State != "running" {
				return errors.New("stage recovery lost its execution fence")
			}
			current.Steps[idx].State = "completed"
			current.Steps[idx].Output = checkpoint.Payload
			current.Steps[idx].FinishedAt = &checkpoint.CreatedAt
			return nil
		})
		return err == nil, err
	}
	return false, nil
}

func (m *Manager) executeAgentStage(ctx context.Context, r *Run, d StepDefinition, idx int) (json.RawMessage, []Artifact, *Approval, error) {
	if m.agent == nil {
		return nil, nil, nil, errors.New("agent engine is not configured")
	}
	result, executionErr := m.agent.ExecuteAgent(ctx, agentRequest(r, d, idx))
	if result == nil {
		if executionErr == nil {
			executionErr = errors.New("agent engine returned no result")
		}
		return nil, nil, nil, fmt.Errorf("agent engine step: %w", executionErr)
	}
	step := &r.Steps[idx]
	step.SessionID, step.Engine = result.SessionID, result.Engine
	r.DSHSessionID, r.RuntimeGeneration = result.SessionID, result.RuntimeGeneration
	verdict, gateErr := validateDeliveryEvidence(d, result)
	if gateErr == nil && boolConfig(d.Config, "evidence_gate") {
		gateErr = validateAcceptanceCoverage(r.Input, verdict)
	}
	if gateErr == nil {
		proof, _ := json.Marshal(map[string]any{"evidence": result.Evidence})
		gateErr = ValidateRevisionProof(r, StepRun{Role: d.Role, Output: proof})
	}
	traceID := ""
	if len(result.Trace) > 0 {
		traceID = newID("artifact")
	}
	traceSummary := map[string]any{"purpose": "diagnostics_only", "completeness": "unknown_legacy_format"}
	var traceHeader map[string]json.RawMessage
	if json.Unmarshal(result.Trace, &traceHeader) == nil {
		for _, key := range []string{"schema", "total_events", "retained_events", "omitted_events", "truncated", "compact_omitted_events"} {
			if v, ok := traceHeader[key]; ok {
				traceSummary[key] = v
			}
		}
		if _, ok := traceHeader["truncated"]; ok {
			delete(traceSummary, "completeness")
		}
	}
	out, _ := json.Marshal(map[string]any{"engine": result.Engine, "engine_response": result.Response, "engine_session_id": result.SessionID, "trace_artifact_id": traceID, "trace_summary": traceSummary, "evidence": result.Evidence, "verdict": verdict, "changed_files": result.ChangedFiles, "patch_artifact": result.Patch != "", "role": d.Role, "agent_id": step.AgentID, "attempt": step.Attempt})
	items := []struct {
		name, media string
		data        []byte
	}{
		{"report.md", "text/markdown", []byte(result.Response)},
		{"evidence.json", "application/json", out},
	}
	if result.Patch != "" {
		items = append(items, struct {
			name, media string
			data        []byte
		}{"changes.patch", "text/x-diff", []byte(result.Patch)})
	}
	if len(result.Trace) > 0 {
		items = append(items, struct {
			name, media string
			data        []byte
		}{"native-trace.json", "application/json", result.Trace})
	}
	artifacts := make([]Artifact, 0, len(items))
	// A cancellation must still retain returned evidence. Unique object keys
	// prevent a retry from overwriting the previous attempt's report or patch.
	persistCtx := context.WithoutCancel(ctx)
	for _, item := range items {
		id := newID("artifact")
		if item.name == "native-trace.json" {
			id = traceID
		}
		name := fmt.Sprintf("%s-attempt-%d-%s", step.ID, step.Attempt, item.name)
		key := filepath.ToSlash(filepath.Join(r.TenantID, r.ID, step.ID, fmt.Sprintf("attempt-%d", step.Attempt), id, item.name))
		if err := m.artifacts.Put(persistCtx, key, item.media, item.data); err != nil {
			return out, artifacts, nil, fmt.Errorf("save execution evidence: %w", err)
		}
		sum := sha256.Sum256(item.data)
		artifacts = append(artifacts, Artifact{ID: id, TenantID: r.TenantID, RunID: r.ID, Name: name, MediaType: item.media, Path: key, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(item.data)), CreatedAt: time.Now().UTC()})
	}
	if executionErr != nil {
		return out, artifacts, nil, fmt.Errorf("agent engine step: %w", executionErr)
	}
	if gateErr != nil {
		return out, artifacts, nil, gateErr
	}
	return out, artifacts, nil, nil
}

func boolConfig(config map[string]any, key string) bool { value, _ := config[key].(bool); return value }

// ValidateDeliveryProof independently recomputes the acceptance gate from the
// saved native evidence. Consumers must not treat a completed step or a cached
// verdict field as sufficient authorization for human acceptance.
func ValidateDeliveryProof(runInput, output json.RawMessage) error {
	var saved struct {
		Response string          `json:"engine_response"`
		Evidence json.RawMessage `json:"evidence"`
	}
	if err := json.Unmarshal(output, &saved); err != nil {
		return fmt.Errorf("delivery evidence gate: invalid stage output: %w", err)
	}
	verdict, err := validateDeliveryEvidence(StepDefinition{Config: map[string]any{"evidence_gate": true}}, &AgentExecutionResult{Response: saved.Response, Evidence: saved.Evidence})
	if err != nil {
		return err
	}
	return validateAcceptanceCoverage(runInput, verdict)
}

func validateAcceptanceCoverage(input json.RawMessage, verdict *DeliveryVerdict) error {
	var source struct {
		Acceptance []string `json:"acceptance"`
	}
	if err := json.Unmarshal(input, &source); err != nil {
		return fmt.Errorf("delivery evidence gate: invalid immutable acceptance input: %w", err)
	}
	if len(source.Acceptance) == 0 {
		return nil
	}
	if verdict == nil {
		return errors.New("delivery evidence gate: acceptance results required")
	}
	coverage := make(map[string]AcceptanceResult, len(verdict.Acceptance))
	for _, item := range verdict.Acceptance {
		key := strings.TrimSpace(item.Criterion)
		if _, exists := coverage[key]; exists {
			return errors.New("delivery evidence gate: duplicate acceptance result")
		}
		coverage[key] = item
	}
	for _, criterion := range source.Acceptance {
		item, exists := coverage[strings.TrimSpace(criterion)]
		if !exists || item.Result != "passed" || strings.TrimSpace(item.Evidence) == "" {
			return fmt.Errorf("delivery evidence gate: acceptance criterion lacks passing evidence: %s", criterion)
		}
	}
	return nil
}

func validateDeliveryEvidence(d StepDefinition, result *AgentExecutionResult) (*DeliveryVerdict, error) {
	verdict := parseDeliveryVerdict(result.Response)
	gate := boolConfig(d.Config, "evidence_gate")
	if !gate && !boolConfig(d.Config, "required_verdict") && !boolConfig(d.Config, "require_commands") {
		return verdict, nil
	}
	if gate || boolConfig(d.Config, "required_verdict") {
		if verdict == nil || strings.TrimSpace(verdict.Summary) == "" {
			return verdict, errors.New("delivery evidence gate: explicit orbit_delivery verdict and summary required")
		}
		if verdict.Verdict != "passed" {
			return verdict, fmt.Errorf("delivery evidence gate: verdict %s: %s", verdict.Verdict, verdict.Summary)
		}
	}
	if gate || boolConfig(d.Config, "require_commands") {
		var evidence struct {
			TurnStatus string `json:"turn_status"`
			Commands   []struct {
				Command  string `json:"command"`
				ExitCode *int   `json:"exit_code"`
			} `json:"commands"`
		}
		if json.Unmarshal(result.Evidence, &evidence) != nil || len(evidence.Commands) == 0 {
			return verdict, errors.New("delivery evidence gate: actual command execution evidence required")
		}
		if evidence.TurnStatus != "completed" {
			return verdict, errors.New("delivery evidence gate: native turn did not complete")
		}
		for _, command := range evidence.Commands {
			if strings.TrimSpace(command.Command) == "" || command.ExitCode == nil || *command.ExitCode != 0 {
				return verdict, errors.New("delivery evidence gate: command missing exit status or failed; resolve before acceptance")
			}
		}
	}
	return verdict, nil
}

func parseDeliveryVerdict(response string) *DeliveryVerdict {
	decode := func(raw string) *DeliveryVerdict {
		var envelope struct {
			Delivery *DeliveryVerdict `json:"orbit_delivery"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(raw)), &envelope) != nil {
			return nil
		}
		if envelope.Delivery != nil {
			switch envelope.Delivery.Verdict {
			case "passed", "failed", "blocked":
				return envelope.Delivery
			}
		}
		return nil
	}
	if verdict := decode(response); verdict != nil {
		return verdict
	}
	parts := strings.Split(response, "```")
	for i := 1; i < len(parts); i += 2 {
		block := strings.TrimSpace(parts[i])
		if strings.HasPrefix(block, "json") {
			block = strings.TrimSpace(strings.TrimPrefix(block, "json"))
		}
		if verdict := decode(block); verdict != nil {
			return verdict
		}
	}
	return nil
}
