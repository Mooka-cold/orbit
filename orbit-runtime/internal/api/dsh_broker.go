package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/runtimeadapter"
	"orbit-runtime/internal/work"
)

func (s *Server) authorizeDSH(w http.ResponseWriter, r *http.Request) bool {
	provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(provided) != len(s.internalRuntimeToken) || subtle.ConstantTimeCompare([]byte(provided), []byte(s.internalRuntimeToken)) != 1 {
		writeError(w, 401, "unauthorized")
		return false
	}
	return true
}

func (s *Server) handleDSHFindAgents(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	items, err := s.broker.FindAgents(r.URL.Query().Get("tenant_id"), r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": items})
}

func (s *Server) handleDSHDelegate(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input struct {
		TenantID   string                  `json:"tenant_id"`
		Assignment organization.Assignment `json:"assignment"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input); err != nil {
		writeError(w, 400, "invalid delegation")
		return
	}
	item, err := s.broker.Delegate(input.TenantID, input.Assignment)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}

func (s *Server) handleDSHMessage(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input struct {
		TenantID string               `json:"tenant_id"`
		ThreadID string               `json:"thread_id"`
		Message  organization.Message `json:"message"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input); err != nil {
		writeError(w, 400, "invalid message")
		return
	}
	item, err := s.broker.SendMessage(input.TenantID, input.ThreadID, input.Message)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleDSHSearchPlugins(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	tenant := r.URL.Query().Get("tenant_id")
	items, err := s.broker.Search(tenant, r.URL.Query().Get("q"), r.URL.Query().Get("kind"))
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"plugins": items})
}
func (s *Server) handleDSHReadResource(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input struct {
		TenantID    string `json:"tenant_id"`
		ResourceRef string `json:"resource_ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, 400, "invalid payload")
		return
	}
	result, err := s.broker.ReadResource(r.Context(), input.TenantID, input.ResourceRef)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) handleDSHInvokePlugin(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input struct {
		TenantID  string          `json:"tenant_id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeError(w, 400, "invalid payload")
		return
	}
	result, err := s.broker.Invoke(r.Context(), input.TenantID, input.Name, input.Arguments)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"plugin": input.Name, "result": result})
}

func (s *Server) handleRuntimeWorkStep(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input work.AgentExecutionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&input); err != nil || input.TenantID == "" || input.RunID == "" {
		writeError(w, http.StatusBadRequest, "tenant_id and run_id are required")
		return
	}
	if s.runtimes == nil {
		writeError(w, http.StatusServiceUnavailable, "runtime registry is unavailable")
		return
	}
	if s.works == nil || s.organization == nil {
		writeError(w, 503, "execution repositories are unavailable")
		return
	}
	run, err := s.works.Run(input.TenantID, input.RunID)
	if err != nil {
		writeError(w, 404, "work run not found")
		return
	}
	if run.State != work.RunRunning {
		writeError(w, 409, "work run is not executing")
		return
	}
	agent, err := s.agentProfile(input.TenantID, input.AgentID)
	if err != nil || agent.Status != "active" {
		writeError(w, 404, "active agent not found")
		return
	}
	engine, fallback := agent.Engine, agent.FallbackEngines
	if input.StepID != "" {
		var bound *work.StepRun
		for i := range run.Steps {
			if run.Steps[i].ID == input.StepID {
				bound = &run.Steps[i]
				break
			}
		}
		if bound == nil || bound.State != "running" || bound.Attempt != input.Attempt {
			writeError(w, 409, "step execution attempt is stale")
			return
		}
		expected := bound.AgentID
		if expected == "" {
			expected = run.OwnerAgentID
		}
		if expected != input.AgentID {
			writeError(w, 403, "agent is not assigned to this step")
			return
		}
		if versions, ok := s.works.(work.VersionRepository); ok {
			version, versionErr := versions.Version(input.TenantID, run.WorkID, run.WorkVersion)
			if versionErr != nil {
				writeError(w, 500, "published execution plan unavailable")
				return
			}
			for _, definition := range version.Steps {
				if definition.ID == bound.DefinitionID {
					input.ReadOnly, input.Role = definition.ReadOnly, definition.Role
					if frozen, ok := definition.Config["engine"].(string); ok && frozen != "" {
						engine, fallback = frozen, nil
					}
					break
				}
			}
		}
		if bound.SessionID != "" && bound.Engine != "" {
			engine, fallback = bound.Engine, nil
			input.SessionID = bound.SessionID
		}
	}
	workspaceID := input.WorkspaceID
	if workspaceID == "" {
		workspaceID = "shared"
	}
	s.recordRuntimeStage(r.Context(), run, input, agent.Name, "task.accepted", agent.Name+" 已接受本阶段任务，正在检查需求与前序交付物。")
	result, decision, err := s.runtimes.Execute(r.Context(), runtimeadapter.RouteRequest{TenantID: input.TenantID, WorkspaceID: workspaceID, Preferred: engine, Fallback: fallback, RequiredCoding: engine == runtimeadapter.EngineCodex || engine == runtimeadapter.EngineClaudeCode}, runtimeadapter.ExecuteRequest{TenantID: input.TenantID, RunID: input.RunID, SessionID: input.SessionID, WorkspaceID: workspaceID, AgentID: input.AgentID, StepID: input.StepID, Role: input.Role, ReadOnly: input.ReadOnly, Objective: input.Objective, Instructions: input.Instructions, Context: input.Context})
	routeJSON, _ := json.Marshal(decision)
	var execution *work.AgentExecutionResult
	if result != nil {
		execution = &work.AgentExecutionResult{Engine: result.Engine, SessionID: result.SessionID, Response: result.Response, RuntimeGeneration: result.RuntimeGeneration, Patch: result.Patch, ChangedFiles: result.ChangedFiles, Trace: result.Trace, Evidence: result.Evidence, RouteDecision: routeJSON}
	}
	journalCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err != nil {
		s.recordRuntimeStage(journalCtx, run, input, agent.Name, "blocker.reported", agent.Name+" 执行中断，部分变更与证据将保留："+truncateRunes(err.Error(), 1000))
		writeJSON(w, 422, map[string]any{"error": err.Error(), "result": execution})
		return
	}
	if execution == nil {
		writeError(w, 502, "runtime returned no execution result")
		return
	}
	s.recordRuntimeStage(journalCtx, run, input, agent.Name, "progress.updated", agent.Name+" 已提交阶段报告，Orbit 正在核验执行证据。\n"+truncateRunes(execution.Response, 1200))
	writeJSON(w, http.StatusOK, execution)
}
