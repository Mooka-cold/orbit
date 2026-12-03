package agenttask

import (
	"context"
	"errors"
)

type ManagedQwenCredential struct {
	BaseURL string
	APIKey  string
	Model   string
}

type ManagedQwenResolver func(context.Context) (ManagedQwenCredential, error)

// ManagedQwenPlanner resolves credentials for every plan request so a key
// rotation takes effect without restarting the task worker.
type ManagedQwenPlanner struct {
	resolve ManagedQwenResolver
}

func NewManagedQwenPlanner(resolve ManagedQwenResolver) *ManagedQwenPlanner {
	return &ManagedQwenPlanner{resolve: resolve}
}

func (p *ManagedQwenPlanner) Name() string { return "qwen-managed" }

func (p *ManagedQwenPlanner) Plan(ctx context.Context, prompt string) ([]string, error) {
	if p == nil || p.resolve == nil {
		return nil, errors.New("managed Qwen credential resolver is not configured")
	}
	credential, err := p.resolve(ctx)
	if err != nil {
		return nil, err
	}
	planner, err := NewQwenPlanner(credential.BaseURL, credential.APIKey, credential.Model)
	if err != nil {
		return nil, err
	}
	return planner.Plan(ctx, prompt)
}
