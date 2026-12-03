package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/runtimeadapter"
)

func (s *Server) handleListRuntimeAdapters(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	workspaceID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	if workspaceID == "" {
		workspaceID = "workspace_default"
	}
	items := s.runtimes.List(r.Context(), tenant, workspaceID)
	writeJSON(w, http.StatusOK, map[string]any{"runtimes": items, "count": len(items)})
}

func (s *Server) handlePreviewRuntimeRoute(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	agentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	if agentID == "" {
		writeError(w, 400, "agent_id is required")
		return
	}
	agent, err := s.agentProfile(tenant, agentID)
	if err != nil {
		writeError(w, 404, "agent not found")
		return
	}
	workspaceID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	if workspaceID == "" {
		workspaceID = "agent_" + agent.ID
	}
	_, decision, routeErr := s.runtimes.Route(r.Context(), runtimeadapter.RouteRequest{TenantID: tenant, WorkspaceID: workspaceID, Preferred: agent.Engine, Fallback: defaultRuntimeFallback(agent), RequiredCoding: hasAgentTag(agent, "orbit_dev_agent") || hasAgentTag(agent, "orbit_test_agent")})
	writeJSON(w, http.StatusOK, map[string]any{"agent": agent, "decision": decision, "routable": routeErr == nil})
}

func (s *Server) agentProfile(tenant, id string) (organization.AgentProfile, error) {
	snapshot, err := s.organization.Snapshot(tenant)
	if err != nil {
		return organization.AgentProfile{}, err
	}
	for _, agent := range snapshot.Agents {
		if agent.ID == id {
			return agent, nil
		}
	}
	return organization.AgentProfile{}, organization.ErrNotFound
}

func defaultRuntimeFallback(agent organization.AgentProfile) []string {
	if len(agent.FallbackEngines) > 0 {
		return agent.FallbackEngines
	}
	if agent.Engine == runtimeadapter.EngineCodex {
		return []string{runtimeadapter.EngineClaudeCode}
	}
	return []string{}
}

func hasAgentTag(agent organization.AgentProfile, target string) bool {
	for _, tag := range agent.Tags {
		if tag == target {
			return true
		}
	}
	return false
}

func (s *Server) selectRoutableAgent(ctx context.Context, tenant, query string, coding bool) (organization.AgentProfile, runtimeadapter.RouteDecision, error) {
	agents, err := s.organization.FindAgents(tenant, query)
	if err != nil {
		return organization.AgentProfile{}, runtimeadapter.RouteDecision{}, err
	}
	for _, agent := range agents {
		if agent.Status != "active" {
			continue
		}
		_, decision, routeErr := s.runtimes.Route(ctx, runtimeadapter.RouteRequest{TenantID: tenant, WorkspaceID: "agent_" + agent.ID, Preferred: agent.Engine, Fallback: defaultRuntimeFallback(agent), RequiredCoding: coding})
		if routeErr == nil {
			return agent, decision, nil
		}
	}
	return organization.AgentProfile{}, runtimeadapter.RouteDecision{}, errors.New("no active agent has an available runtime")
}
