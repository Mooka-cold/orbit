package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"orbit-runtime/internal/codexapp"
	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/teammemory"
	"orbit-runtime/internal/work"
	"orbit-runtime/internal/workspace"
)

const (
	maxRequirementContextMessages = 20
	maxRequirementContextRunes    = 32000
	maxRequirementMessageRunes    = 12000
)

type requirementDevelopmentContext struct {
	Requirement    requirement.Requirement   `json:"requirement"`
	ThreadSummary  string                    `json:"thread_summary,omitempty"`
	ContextVersion int64                     `json:"context_version"`
	Participants   []requirement.Participant `json:"participants"`
	Messages       []requirement.Message     `json:"messages"`
	Tasks          []requirement.Task        `json:"tasks"`
	MemoryPack     *teammemory.ContextPack   `json:"memory_pack,omitempty"`
}

func (s *Server) handleCodexStatus(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	status := s.codex.Status()
	configuredAgent := ""
	credentialConfigured := status.AuthMode == "local_codex_login"
	if s.organization != nil {
		if snapshot, err := s.organization.Snapshot(tenant); err == nil {
			for _, agent := range snapshot.Agents {
				if agent.Engine == codexapp.Engine {
					configuredAgent = agent.ID
					break
				}
			}
		}
	}
	if s.control != nil {
		if credentials, err := s.control.ListCredentials(tenant); err == nil {
			for _, item := range credentials {
				if item.Provider == "openai" {
					credentialConfigured = true
					break
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtime": status, "dev_agent_id": configuredAgent, "credential_configured": credentialConfigured, "local_runner": status.ExecutionHost == "local_mac"})
}

func (s *Server) handleCreateOrbitDevTask(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	if s.runtimes == nil {
		writeError(w, 503, "Agent Runtime registry is not ready")
		return
	}
	var input struct {
		Objective    string `json:"objective"`
		Instructions string `json:"instructions"`
	}
	if err := decodeBody(w, r, &input); err != nil || strings.TrimSpace(input.Objective) == "" {
		writeError(w, 400, "objective is required")
		return
	}
	agent, route, err := s.selectRoutableAgent(r.Context(), tenant, "orbit_dev_agent", true)
	if err != nil {
		writeError(w, 409, "create a development Agent with an available coding Runtime before assigning work")
		return
	}
	agentID := agent.ID
	draft, err := s.works.CreateDraft(tenant, work.CreateDraftRequest{Prompt: input.Objective, Name: "研发 · " + shortText(input.Objective, 28), OwnerAgentID: agentID})
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	steps := []work.StepDefinition{
		{ID: "runtime_implement", Name: "研发 Agent 实现与测试", Kind: work.StepAgent, Instructions: strings.TrimSpace(input.Instructions + "\n" + input.Objective)},
		{ID: "review_patch", Name: "人工审查代码补丁", Kind: work.StepApproval, Instructions: "检查 Runtime 产出的变更、测试结果和风险后决定是否接受"},
	}
	inputs, outputs := []work.PortDefinition{}, []work.PortDefinition{{ID: "code_patch", Name: "代码补丁", Kind: "artifact", Required: true, MediaTypes: []string{"text/x-diff"}, Plugin: "artifact.store"}}
	draft, err = s.works.Update(tenant, draft.ID, work.UpdateRequest{Steps: &steps, InputPorts: &inputs, OutputPorts: &outputs})
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	draft, err = s.works.Publish(tenant, draft.ID)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	runInput, _ := json.Marshal(map[string]any{"objective": input.Objective, "instructions": input.Instructions, "repository": "orbit"})
	run, err := s.works.CreateRun(tenant, draft.ID, work.StartRunRequest{Input: runInput, TriggerType: "manual", IdempotencyKey: "dev:" + draft.ID})
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"work": draft, "run": run, "agent_id": agentID, "runtime_route": route})
}

func (s *Server) handleStartRequirementDevelopment(w http.ResponseWriter, r *http.Request) {
	s.startTeamDelivery(w, r)
}

func buildRequirementDevelopmentContext(detail *requirement.Detail) requirementDevelopmentContext {
	context := requirementDevelopmentContext{
		Requirement:    detail.Requirement,
		ThreadSummary:  strings.TrimSpace(detail.Thread.Summary),
		ContextVersion: detail.Thread.ContextVersion,
		Participants:   append([]requirement.Participant(nil), detail.Thread.Participants...),
		Tasks:          append([]requirement.Task(nil), detail.Tasks...),
	}

	remaining := maxRequirementContextRunes
	selected := make([]requirement.Message, 0, min(maxRequirementContextMessages, len(detail.Thread.Messages)))
	for i := len(detail.Thread.Messages) - 1; i >= 0 && len(selected) < maxRequirementContextMessages && remaining > 0; i-- {
		message := detail.Thread.Messages[i]
		if message.SenderType != "human" && message.SenderType != "agent" {
			continue
		}
		content := strings.TrimSpace(message.Content)
		if content == "" {
			continue
		}
		limit := min(maxRequirementMessageRunes, remaining)
		message.Content = truncateRunes(content, limit)
		remaining -= len([]rune(message.Content))
		selected = append(selected, message)
	}
	for left, right := 0, len(selected)-1; left < right; left, right = left+1, right-1 {
		selected[left], selected[right] = selected[right], selected[left]
	}
	context.Messages = selected
	return context
}

func truncateRunes(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}

func shortText(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

func (s *Server) handleCreateOrbitDevAgent(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	if s.codex == nil {
		writeError(w, http.StatusServiceUnavailable, "Codex runtime is not configured")
		return
	}
	snapshot, err := s.organization.Snapshot(tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	for _, existing := range snapshot.Agents {
		if existing.Engine == codexapp.Engine && strings.EqualFold(existing.Name, "Orbit Dev Agent") {
			writeJSON(w, http.StatusOK, existing)
			return
		}
	}
	agent, err := s.organization.CreateAgent(tenant, organization.AgentProfile{Name: "Orbit Dev Agent", Tags: []string{"orbit_dev_agent", "software_engineering", "codex"}, Engine: codexapp.Engine, Model: "local Codex", SuccessRate: 1})
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	if s.workspace != nil {
		workspaceID := "agent_" + agent.ID
		if _, err := s.workspace.CreateWorkspace(r.Context(), tenant, workspace.Workspace{ID: workspaceID, Name: agent.Name + " 工作空间", Kind: "agent", OwnerAgentID: agent.ID}); err != nil {
			writeError(w, 500, "agent created but workspace provisioning failed: "+err.Error())
			return
		}
		_, _ = s.workspace.CreateMount(r.Context(), tenant, workspace.Mount{WorkspaceID: workspaceID, AgentID: agent.ID, Access: "write", MountPath: "/workspace"})
		_, _ = s.workspace.CreateMount(r.Context(), tenant, workspace.Mount{WorkspaceID: "workspace_default", AgentID: agent.ID, Access: "read", MountPath: "/company"})
	}
	writeJSON(w, http.StatusCreated, agent)
}
