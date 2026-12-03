package governance

import (
	"context"
	"encoding/json"
	"errors"

	"orbit-runtime/internal/work"
)

type limits struct {
	MaxRunCostUSD  float64  `json:"max_run_cost_usd"`
	MaxSteps       int      `json:"max_steps"`
	AllowedPlugins []string `json:"allowed_plugins"`
}

func (s *Store) BeforeStep(ctx context.Context, run *work.Run, step work.StepDefinition) error {
	policies, err := s.Policies(ctx, run.TenantID)
	if err != nil {
		return err
	}
	var limit limits
	for _, policy := range policies {
		if policy.State == "active" {
			_ = json.Unmarshal(policy.Definition, &limit)
			break
		}
	}
	if limit.MaxRunCostUSD > 0 && run.CostUSD >= limit.MaxRunCostUSD {
		return errors.New("tenant policy budget exhausted")
	}
	if limit.MaxSteps > 0 && len(run.Steps) > limit.MaxSteps {
		return errors.New("tenant policy maximum Work steps exceeded")
	}
	if len(limit.AllowedPlugins) > 0 && step.Skill != "" {
		allowed := false
		for _, name := range limit.AllowedPlugins {
			if name == step.Skill {
				allowed = true
			}
		}
		if !allowed {
			return errors.New("plugin is blocked by tenant policy")
		}
	}
	return nil
}
func (s *Store) AfterStep(ctx context.Context, run *work.Run, _ work.StepDefinition, output json.RawMessage) error {
	if err := s.RecordUsage(ctx, run.TenantID, run.ID, run.OwnerAgentID, "work.step", "count", 1); err != nil {
		return err
	}
	return s.RecordUsage(ctx, run.TenantID, run.ID, run.OwnerAgentID, "output.bytes", "bytes", float64(len(output)))
}
