package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const maxRepairRounds = 2
const repairWindow = time.Hour

type DeliveryFinding struct {
	Category     string `json:"category"`
	File         string `json:"file"`
	Summary      string `json:"summary"`
	Reproduction string `json:"reproduction"`
	Expected     string `json:"expected"`
}

// A repaired revision may not reuse a proof from an earlier patch. Hashes are
// computed by the native adapter, not accepted from the model verdict.
func ValidateRevisionProof(r *Run, stage StepRun) error {
	if stage.Role != "test" && stage.Role != "review" {
		return nil
	}
	var setup struct {
		Schema string `json:"delivery_schema"`
	}
	_ = json.Unmarshal(r.Input, &setup)
	if setup.Schema != "orbit.delivery/v1" {
		return nil
	}
	hash := func(raw json.RawMessage) string {
		var o struct {
			Evidence struct {
				Hash string `json:"patch_sha256"`
			} `json:"evidence"`
		}
		_ = json.Unmarshal(raw, &o)
		return o.Evidence.Hash
	}
	for _, dev := range r.Steps {
		if dev.Role == "implement" && dev.Attempt > 1 {
			if hash(dev.Output) == "" || hash(stage.Output) != hash(dev.Output) {
				return errors.New("delivery evidence gate: verification does not match current repaired patch")
			}
		}
	}
	return nil
}

// Only explicit, reproducible code findings may return control to development.
// Infrastructure, blocked verdicts, human decisions and ambiguous failures stop.
func repairFindings(r *Run, idx int) []DeliveryFinding {
	var setup struct {
		Schema   string `json:"delivery_schema"`
		Prepared bool   `json:"delivery_prepared"`
	}
	if json.Unmarshal(r.Input, &setup) != nil || setup.Schema != "orbit.delivery/v1" || !setup.Prepared || r.ApprovalID != "" || idx < 0 || idx >= len(r.Steps) {
		return nil
	}
	step := r.Steps[idx]
	if step.Role != "test" && step.Role != "review" {
		return nil
	}
	var output struct {
		Response string `json:"engine_response"`
		Evidence struct {
			Status   string            `json:"turn_status"`
			Commands []json.RawMessage `json:"commands"`
		} `json:"evidence"`
	}
	if json.Unmarshal(step.Output, &output) != nil || output.Evidence.Status != "completed" || len(output.Evidence.Commands) == 0 {
		return nil
	}
	verdict := parseDeliveryVerdict(output.Response)
	if verdict == nil || verdict.Verdict != "failed" {
		return nil
	}
	if len(verdict.Findings) == 0 || len(verdict.Findings) > 20 {
		return nil
	}
	for _, f := range verdict.Findings {
		if f.Category != "code" || strings.TrimSpace(f.File) == "" || strings.TrimSpace(f.Summary) == "" || strings.TrimSpace(f.Reproduction) == "" || strings.TrimSpace(f.Expected) == "" {
			return nil
		}
	}
	return verdict.Findings
}

func (m *Manager) repairDeadline(r *Run) (time.Time, error) {
	recorder, ok := m.store.(ExecutionRecorder)
	if !ok {
		return time.Time{}, nil
	}
	history, err := recorder.ListCheckpoints(r.TenantID, r.ID)
	if err != nil {
		return time.Time{}, err
	}
	var start time.Time
	for _, cp := range history {
		if cp.Kind == "repair_requested" && (start.IsZero() || cp.CreatedAt.Before(start)) {
			start = cp.CreatedAt
		}
	}
	if start.IsZero() {
		return time.Time{}, nil
	}
	return start.Add(repairWindow), nil
}

func (m *Manager) scheduleRepair(r *Run, idx int, cause error) (bool, error) {
	if !strings.HasPrefix(cause.Error(), "delivery evidence gate:") {
		return false, nil
	}
	findings := repairFindings(r, idx)
	if len(findings) == 0 {
		return false, nil
	}
	dev := -1
	for i, step := range r.Steps {
		if step.Role == "implement" {
			if dev != -1 {
				return false, errors.New("ambiguous development role")
			}
			dev = i
		}
	}
	if dev < 0 || dev >= idx {
		return false, nil
	}
	// Attempts never decrease, even across explicit Retry: the bound cannot be
	// bypassed by restarting a worker or pressing recovery again.
	if r.Steps[dev].Attempt > maxRepairRounds {
		return false, errors.New("automatic repair limit reached; human intervention required")
	}
	deadline, err := m.repairDeadline(r)
	if err != nil {
		return false, err
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return false, errors.New("automatic repair time budget exhausted; human intervention required")
	}
	_, ok := m.store.(ExecutionRecorder)
	if !ok {
		return false, errors.New("durable repair evidence unavailable")
	}
	payload, _ := json.Marshal(map[string]any{"round": r.Steps[dev].Attempt, "failed_step": r.Steps[idx], "findings": findings, "artifacts": r.Artifacts})
	if err := m.checkpoint(r, &r.Steps[idx], "repair_requested", fmt.Sprintf("第 %d 轮返修：%s", r.Steps[dev].Attempt, findings[0].Summary), false, payload); err != nil {
		return false, err
	}
	_, err = m.update(r.TenantID, r.ID, func(cur *Run) error {
		if cur.State != RunRunning || cur.ApprovalID != "" || cur.Steps[idx].Attempt != r.Steps[idx].Attempt || cur.Steps[idx].State != "running" {
			return errors.New("repair lost its execution fence")
		}
		for i := dev; i < len(cur.Steps); i++ {
			cur.Steps[i].State = "pending"
			cur.Steps[i].Error = ""
			cur.Steps[i].StartedAt = nil
			cur.Steps[i].FinishedAt = nil
		}
		// Old outputs are historical feedback only while pending. The state gates
		// invalidate all prior passes; each new attempt creates separate artifacts.
		cur.Error = ""
		cur.FinishedAt = nil
		return nil
	})
	return err == nil, err
}

func (m *Manager) repairStepContext(ctx context.Context, r *Run) (context.Context, context.CancelFunc, error) {
	deadline, err := m.repairDeadline(r)
	if err != nil {
		return nil, nil, err
	}
	if deadline.IsZero() {
		return ctx, func() {}, nil
	}
	if !time.Now().Before(deadline) {
		return nil, nil, errors.New("automatic repair time budget exhausted; human intervention required")
	}
	child, cancel := context.WithDeadline(ctx, deadline)
	return child, cancel, nil
}
