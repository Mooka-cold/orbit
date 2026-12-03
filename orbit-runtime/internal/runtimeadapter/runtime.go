// Package runtimeadapter defines the engine-neutral boundary between Orbit's
// durable enterprise control plane and replaceable agent runtimes.
package runtimeadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

const (
	EngineDSH        = "deepseek-harness"
	EngineCodex      = "codex"
	EngineClaudeCode = "claude-code"
)

type State string

const (
	StateReady        State = "ready"
	StateOnDemand     State = "on_demand"
	StateDegraded     State = "degraded"
	StateUnconfigured State = "unconfigured"
)

type Capabilities struct {
	Planning       bool `json:"planning"`
	Coding         bool `json:"coding"`
	ToolUse        bool `json:"tool_use"`
	FileWrite      bool `json:"file_write"`
	Shell          bool `json:"shell"`
	Resume         bool `json:"resume"`
	Streaming      bool `json:"streaming"`
	NativeApproval bool `json:"native_approval"`
}

type Descriptor struct {
	ID            string       `json:"id"`
	DisplayName   string       `json:"display_name"`
	State         State        `json:"state"`
	Version       string       `json:"version,omitempty"`
	Model         string       `json:"model,omitempty"`
	ExecutionHost string       `json:"execution_host,omitempty"`
	AuthMode      string       `json:"auth_mode,omitempty"`
	Capabilities  Capabilities `json:"capabilities"`
	LastError     string       `json:"last_error,omitempty"`
}

type ExecuteRequest struct {
	TenantID     string          `json:"tenant_id"`
	RunID        string          `json:"run_id"`
	SessionID    string          `json:"session_id,omitempty"`
	WorkspaceID  string          `json:"workspace_id"`
	AgentID      string          `json:"agent_id"`
	StepID       string          `json:"step_id,omitempty"`
	Role         string          `json:"role,omitempty"`
	ReadOnly     bool            `json:"read_only,omitempty"`
	Objective    string          `json:"objective"`
	Instructions string          `json:"instructions"`
	Context      json.RawMessage `json:"context"`
}

type ExecuteResult struct {
	Engine            string          `json:"engine"`
	SessionID         string          `json:"session_id"`
	Response          string          `json:"response"`
	RuntimeGeneration int             `json:"runtime_generation,omitempty"`
	Patch             string          `json:"patch,omitempty"`
	ChangedFiles      []string        `json:"changed_files,omitempty"`
	Trace             json.RawMessage `json:"trace,omitempty"`
	Evidence          json.RawMessage `json:"evidence,omitempty"`
}

type Adapter interface {
	Descriptor(context.Context, string, string) Descriptor
	Execute(context.Context, ExecuteRequest) (*ExecuteResult, error)
}

type RouteRequest struct {
	TenantID       string   `json:"tenant_id"`
	WorkspaceID    string   `json:"workspace_id"`
	Preferred      string   `json:"preferred"`
	Fallback       []string `json:"fallback,omitempty"`
	RequiredCoding bool     `json:"required_coding,omitempty"`
}

type RouteCandidate struct {
	Engine string `json:"engine"`
	State  State  `json:"state"`
	Reason string `json:"reason"`
}

type RouteDecision struct {
	Selected   string           `json:"selected,omitempty"`
	Reason     string           `json:"reason"`
	Candidates []RouteCandidate `json:"candidates"`
}

type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
}

func NewRegistry() *Registry { return &Registry{adapters: map[string]Adapter{}} }

func (r *Registry) Register(adapter Adapter) error {
	if adapter == nil {
		return errors.New("runtime adapter is required")
	}
	descriptor := adapter.Descriptor(context.Background(), "", "")
	id := strings.TrimSpace(descriptor.ID)
	if id == "" {
		return errors.New("runtime adapter id is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.adapters[id]; exists {
		return fmt.Errorf("runtime adapter %q already registered", id)
	}
	r.adapters[id] = adapter
	return nil
}

func (r *Registry) List(ctx context.Context, tenantID, workspaceID string) []Descriptor {
	r.mu.RLock()
	adapters := make([]Adapter, 0, len(r.adapters))
	for _, adapter := range r.adapters {
		adapters = append(adapters, adapter)
	}
	r.mu.RUnlock()
	items := make([]Descriptor, 0, len(adapters))
	for _, adapter := range adapters {
		items = append(items, adapter.Descriptor(ctx, tenantID, workspaceID))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

func (r *Registry) Route(ctx context.Context, request RouteRequest) (Adapter, RouteDecision, error) {
	order := uniqueEngines(append([]string{request.Preferred}, request.Fallback...))
	decision := RouteDecision{Candidates: []RouteCandidate{}}
	for index, engine := range order {
		r.mu.RLock()
		adapter := r.adapters[engine]
		r.mu.RUnlock()
		if adapter == nil {
			decision.Candidates = append(decision.Candidates, RouteCandidate{Engine: engine, State: StateUnconfigured, Reason: "adapter is not registered"})
			continue
		}
		descriptor := adapter.Descriptor(ctx, request.TenantID, request.WorkspaceID)
		if request.RequiredCoding && !descriptor.Capabilities.Coding {
			decision.Candidates = append(decision.Candidates, RouteCandidate{Engine: engine, State: descriptor.State, Reason: "coding capability is required"})
			continue
		}
		if descriptor.State != StateReady && descriptor.State != StateOnDemand {
			reason := descriptor.LastError
			if reason == "" {
				reason = "runtime is not available"
			}
			decision.Candidates = append(decision.Candidates, RouteCandidate{Engine: engine, State: descriptor.State, Reason: reason})
			continue
		}
		reason := "preferred runtime is available"
		if index > 0 {
			reason = "preferred runtime was unavailable; selected configured fallback before execution"
		}
		decision.Selected, decision.Reason = engine, reason
		decision.Candidates = append(decision.Candidates, RouteCandidate{Engine: engine, State: descriptor.State, Reason: reason})
		return adapter, decision, nil
	}
	decision.Reason = "no authorized runtime satisfies the requested capabilities"
	return nil, decision, errors.New(decision.Reason)
}

func (r *Registry) Execute(ctx context.Context, route RouteRequest, request ExecuteRequest) (*ExecuteResult, RouteDecision, error) {
	adapter, decision, err := r.Route(ctx, route)
	if err != nil {
		return nil, decision, err
	}
	// Do not silently retry another engine after Execute begins. An adapter may
	// already have changed files or called tools even when it returns an error.
	result, err := adapter.Execute(ctx, request)
	return result, decision, err
}

func uniqueEngines(values []string) []string {
	seen, output := map[string]bool{}, []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			output = append(output, value)
		}
	}
	return output
}

type Unavailable struct{ Info Descriptor }

func (u Unavailable) Descriptor(context.Context, string, string) Descriptor { return u.Info }
func (u Unavailable) Execute(context.Context, ExecuteRequest) (*ExecuteResult, error) {
	return nil, errors.New("runtime is not configured")
}
