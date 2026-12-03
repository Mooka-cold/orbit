package runtimeadapter

import (
	"context"
	"encoding/json"
	"strings"

	"orbit-runtime/internal/codexapp"
	"orbit-runtime/internal/enterprise"
)

type Codex struct{ Runtime codexapp.Runtime }

func (a Codex) Descriptor(context.Context, string, string) Descriptor {
	if a.Runtime == nil {
		return Descriptor{ID: EngineCodex, DisplayName: "Codex", State: StateUnconfigured, Capabilities: codingCapabilities(), LastError: "Codex App Server is not configured"}
	}
	status := a.Runtime.Status()
	state := State(status.State)
	if state == "" {
		state = StateDegraded
	}
	return Descriptor{ID: EngineCodex, DisplayName: "Codex", State: state, Model: status.Model, ExecutionHost: status.ExecutionHost, AuthMode: status.AuthMode, Capabilities: codingCapabilities(), LastError: status.LastError}
}

func (a Codex) Execute(ctx context.Context, input ExecuteRequest) (*ExecuteResult, error) {
	result, err := a.Runtime.Execute(ctx, codexapp.ExecuteRequest{TenantID: input.TenantID, RunID: input.RunID, ThreadID: input.SessionID, WorkspaceID: input.WorkspaceID, AgentID: input.AgentID, StepID: input.StepID, Role: input.Role, ReadOnly: input.ReadOnly, Objective: input.Objective, Instructions: input.Instructions, Context: input.Context})
	if result == nil {
		return nil, err
	}
	trace, _ := json.Marshal(result.Events)
	if len(result.RawTrace) > 0 {
		trace = result.RawTrace
	}
	return &ExecuteResult{Engine: EngineCodex, SessionID: result.ThreadID, Response: result.Response, Patch: result.Patch, ChangedFiles: result.ChangedFiles, Trace: trace, Evidence: result.Evidence}, err
}

type DSH struct{ Control *enterprise.Controller }

func (a DSH) Descriptor(_ context.Context, tenantID, workspaceID string) Descriptor {
	capabilities := Capabilities{Planning: true, ToolUse: true, Resume: true, Streaming: true}
	if a.Control == nil {
		return Descriptor{ID: EngineDSH, DisplayName: "DeepSeek Harness", State: StateUnconfigured, Version: enterprise.PinnedDSHVersion, Capabilities: capabilities, LastError: "DSH control plane is not configured"}
	}
	status := a.Control.RuntimeStatus(tenantID, workspaceID)
	state := StateOnDemand
	if status.State == enterprise.RuntimeReady {
		state = StateReady
	} else if status.State == enterprise.RuntimeUnconfigured {
		state = StateUnconfigured
	} else if status.State == enterprise.RuntimeDegraded {
		state = StateDegraded
	}
	return Descriptor{ID: EngineDSH, DisplayName: "DeepSeek Harness", State: state, Version: status.PinnedDSH, Model: status.Model, ExecutionHost: "runtime-worker", AuthMode: "tenant_model_credential", Capabilities: capabilities, LastError: status.LastError}
}

func (a DSH) Execute(ctx context.Context, input ExecuteRequest) (*ExecuteResult, error) {
	workspaceID := strings.TrimSpace(input.WorkspaceID)
	if workspaceID == "" {
		workspaceID = "shared"
	}
	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" {
		session, err := a.Control.CreateSession(input.TenantID, enterprise.CreateSessionRequest{Title: "WorkRun " + input.RunID, WorkspaceID: workspaceID, AgentID: input.AgentID})
		if err != nil {
			return nil, err
		}
		sessionID = session.ID
	}
	prompt := "You are executing one governed Orbit WorkRun step. First use orbit_search_plugins to inspect authorized capabilities. Use orbit_read_resource or orbit_invoke_plugin only when the supplied context contains the required inputs. Do not invent data or claim an invocation that did not occur. Return a concise evidence-based analysis.\n\nObjective: " + input.Objective + "\nInstructions: " + input.Instructions + "\nContext JSON: " + string(input.Context)
	result, err := a.Control.Prompt(ctx, input.TenantID, sessionID, enterprise.PromptRequest{Content: prompt})
	if err != nil {
		return nil, err
	}
	session, err := a.Control.Session(input.TenantID, sessionID)
	if err != nil {
		return nil, err
	}
	return &ExecuteResult{Engine: EngineDSH, SessionID: sessionID, Response: result.Response, RuntimeGeneration: session.RuntimeGeneration}, nil
}

func codingCapabilities() Capabilities {
	return Capabilities{Planning: true, Coding: true, ToolUse: true, FileWrite: true, Shell: true, Resume: true, Streaming: true, NativeApproval: true}
}
