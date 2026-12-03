package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"orbit-runtime/internal/governance"
	"orbit-runtime/internal/work"
)

func (s *Server) governanceIdentity(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return "", "", false
	}
	actor := "local"
	if s.auth != nil {
		if session, yes := s.requireSession(w, r); yes {
			actor = session.User.ID
		} else {
			return "", "", false
		}
	}
	return tenant, actor, true
}
func (s *Server) handlePolicies(w http.ResponseWriter, r *http.Request) {
	tenant, _, ok := s.governanceIdentity(w, r)
	if !ok {
		return
	}
	items, err := s.governance.Policies(r.Context(), tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"policies": items})
}
func (s *Server) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	tenant, actor, ok := s.governanceIdentity(w, r)
	if !ok {
		return
	}
	var input struct {
		Definition json.RawMessage `json:"definition"`
	}
	if err := decodeBody(w, r, &input); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.governance.CreatePolicy(r.Context(), tenant, actor, input.Definition)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	_ = s.governance.Audit(r.Context(), governance.AuditEvent{TenantID: tenant, ActorID: actor, Action: "policy.created", TargetType: "policy", TargetID: item.ID, RequestID: r.Header.Get("X-Request-ID")})
	writeJSON(w, 201, item)
}
func (s *Server) handleAuditEvents(w http.ResponseWriter, r *http.Request) {
	tenant, _, ok := s.governanceIdentity(w, r)
	if !ok {
		return
	}
	items, err := s.governance.Audits(r.Context(), tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"events": items})
}
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	tenant, _, ok := s.governanceIdentity(w, r)
	if !ok {
		return
	}
	items, err := s.governance.Usage(r.Context(), tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"usage": items})
}
func (s *Server) handleCreateHandoff(w http.ResponseWriter, r *http.Request) {
	tenant, actor, ok := s.governanceIdentity(w, r)
	if !ok {
		return
	}
	run, err := s.works.Run(tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "work run not found")
		return
	}
	target := "codex"
	var input struct {
		TargetEngine string `json:"target_engine"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	if strings.TrimSpace(input.TargetEngine) != "" {
		target = input.TargetEngine
	}
	checkpoints := []any{}
	if recorder, yes := s.works.(interface {
		ListCheckpoints(string, string) ([]work.RunCheckpoint, error)
	}); yes {
		if values, e := recorder.ListCheckpoints(tenant, run.ID); e == nil {
			for _, value := range values {
				checkpoints = append(checkpoints, value)
			}
		}
	}
	manifest, _ := json.Marshal(map[string]any{"schema": "orbit.handoff/v1", "run": run, "checkpoints": checkpoints, "instructions": "Continue from the latest safe checkpoint; do not repeat completed side effects.", "context_rebuild": map[string]any{"dsh_session_id": run.DSHSessionID, "workspace": "shared"}})
	item, err := s.governance.CreateHandoff(r.Context(), tenant, run.ID, target, manifest)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	_ = s.governance.Audit(r.Context(), governance.AuditEvent{TenantID: tenant, ActorID: actor, Action: "handoff.created", TargetType: "work_run", TargetID: run.ID})
	writeJSON(w, 201, item)
}
func (s *Server) handleAcceptHandoff(w http.ResponseWriter, r *http.Request) {
	tenant, actor, ok := s.governanceIdentity(w, r)
	if !ok {
		return
	}
	item, err := s.governance.AcceptHandoff(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "handoff not found")
		return
	}
	_ = s.governance.Audit(r.Context(), governance.AuditEvent{TenantID: tenant, ActorID: actor, Action: "handoff.accepted", TargetType: "handoff", TargetID: item.ID})
	writeJSON(w, 200, item)
}
