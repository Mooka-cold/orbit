// Package api exposes Orbit's authenticated control-plane and internal worker APIs.
//
//	GET  /api/health                   liveness
//	GET  /api/runs                     list run summaries (most recent first)
//	GET  /api/runs/{id}                full trace (all spans) for a run
//	POST /api/runs                     submit an Intent JSON, get a run back
//	GET  /api/skills                   list registered skills
//	GET  /api/agents                   list agents (derived from runs + memory)
//	GET  /api/agents/{id}              one agent view
//	GET  /api/agents/{id}/memory       per-agent memory (hard isolation)
//	POST /api/agents/{id}/memory       agent self-writes a memory record
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"orbit-runtime/internal/agenttask"
	"orbit-runtime/internal/artifactstore"
	"orbit-runtime/internal/auth"
	"orbit-runtime/internal/business"
	"orbit-runtime/internal/codexapp"
	"orbit-runtime/internal/credential"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/governance"
	"orbit-runtime/internal/intent"
	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/pluginbroker"
	"orbit-runtime/internal/registry"
	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/runtimeadapter"
	"orbit-runtime/internal/service"
	"orbit-runtime/internal/span"
	"orbit-runtime/internal/teammemory"
	"orbit-runtime/internal/work"
	"orbit-runtime/internal/workspace"
)

type Server struct {
	svc                  *service.Service
	log                  *slog.Logger
	tasks                *agenttask.Manager
	control              *enterprise.Controller
	auth                 auth.Repository
	works                work.Repository
	workManager          *work.Manager
	registry             *registry.Store
	organization         *organization.Store
	inlineWorkExecution  bool
	artifactStore        artifactstore.Store
	workspace            *workspace.Service
	broker               *pluginbroker.Broker
	internalRuntimeToken string
	governance           *governance.Store
	business             *business.Store
	requirements         *requirement.Store
	teamMemory           *teammemory.Store
	codex                codexapp.Runtime
	runtimes             *runtimeadapter.Registry
}

func (s *Server) EnableGovernance(store *governance.Store) *Server { s.governance = store; return s }
func (s *Server) EnableBusiness(store *business.Store) *Server     { s.business = store; return s }
func (s *Server) EnableRequirements(store *requirement.Store) *Server {
	s.requirements = store
	return s
}
func (s *Server) EnableTeamMemory(store *teammemory.Store) *Server { s.teamMemory = store; return s }
func (s *Server) EnableCodex(runtime codexapp.Runtime) *Server     { s.codex = runtime; return s }
func (s *Server) EnableRuntimeRegistry(registry *runtimeadapter.Registry) *Server {
	s.runtimes = registry
	return s
}

func (s *Server) EnableWorkspace(service *workspace.Service) *Server { s.workspace = service; return s }
func (s *Server) EnableDSHBroker(broker *pluginbroker.Broker, token string) *Server {
	s.broker = broker
	s.internalRuntimeToken = token
	return s
}

func (s *Server) EnablePlatform(works work.Repository, manager *work.Manager, skills *registry.Store, org *organization.Store) *Server {
	s.works, s.workManager, s.registry, s.organization = works, manager, skills, org
	s.inlineWorkExecution = true
	return s
}

func (s *Server) DisableInlineWorkExecution() *Server {
	s.inlineWorkExecution = false
	return s
}

func (s *Server) EnableArtifactStore(store artifactstore.Store) *Server {
	s.artifactStore = store
	return s
}

func New(svc *service.Service, log *slog.Logger) *Server {
	return &Server{svc: svc, log: log}
}

func NewWithTasks(svc *service.Service, log *slog.Logger, tasks *agenttask.Manager) *Server {
	return &Server{svc: svc, log: log, tasks: tasks}
}

func NewWithTasksAndEnterprise(svc *service.Service, log *slog.Logger, tasks *agenttask.Manager, control *enterprise.Controller) *Server {
	return &Server{svc: svc, log: log, tasks: tasks, control: control}
}

func NewEnterpriseServer(svc *service.Service, log *slog.Logger, tasks *agenttask.Manager, control *enterprise.Controller, identities auth.Repository) *Server {
	return &Server{svc: svc, log: log, tasks: tasks, control: control, auth: identities}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	if s.auth != nil {
		mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
		mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
		mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
		mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
		mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
		mux.HandleFunc("GET /api/admin/users", s.handleListUsers)
		mux.HandleFunc("POST /api/admin/users", s.handleCreateUser)
		mux.HandleFunc("GET /api/admin/tenants", s.handleAdminTenants)
	}
	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("GET /api/runs/{id}", s.handleGetRun)
	mux.HandleFunc("POST /api/runs", s.handleCreateRun)
	mux.HandleFunc("GET /api/skills", s.handleListSkills)
	if s.works != nil {
		mux.HandleFunc("GET /api/works", s.handleListWorks)
		mux.HandleFunc("POST /api/works/drafts", s.handleCreateWorkDraft)
		mux.HandleFunc("GET /api/works/{id}", s.handleGetWork)
		mux.HandleFunc("PATCH /api/works/{id}", s.handleUpdateWork)
		mux.HandleFunc("POST /api/works/{id}/publish", s.handlePublishWork)
		mux.HandleFunc("GET /api/works/{id}/runs", s.handleListWorkRuns)
		mux.HandleFunc("POST /api/works/{id}/runs", s.handleStartWorkRun)
		mux.HandleFunc("POST /api/works/{id}/triggers", s.handleCreateTrigger)
		mux.HandleFunc("GET /api/work-runs", s.handleListAllWorkRuns)
		mux.HandleFunc("GET /api/work-runs/{id}", s.handleGetWorkRun)
		mux.HandleFunc("POST /api/work-runs/{id}/cancel", s.handleCancelWorkRun)
		mux.HandleFunc("POST /api/work-runs/{id}/retry", s.handleRetryWorkRun)
		mux.HandleFunc("POST /api/approvals/{id}/decide", s.handleDecideApproval)
		mux.HandleFunc("GET /api/artifacts/{id}", s.handleDownloadArtifact)
		mux.HandleFunc("POST /api/triggers/webhook/{id}", s.handleWebhookTrigger)
	}
	if s.registry != nil {
		mux.HandleFunc("GET /api/skill-registry/search", s.handleSearchSkills)
		mux.HandleFunc("GET /api/plugin-registry/search", s.handleSearchSkills)
		mux.HandleFunc("GET /api/plugins", s.handleSearchSkills)
		mux.HandleFunc("POST /api/skill-registry", s.handleUpsertSkill)
		mux.HandleFunc("POST /api/capabilities", s.handleIssueCapability)
	}
	if s.workspace != nil {
		mux.HandleFunc("GET /api/workspaces", s.handleListWorkspaces)
		mux.HandleFunc("POST /api/workspaces", s.handleCreateWorkspace)
		mux.HandleFunc("GET /api/resources", s.handleListResources)
		mux.HandleFunc("POST /api/resources/upload", s.handleUploadResource)
		mux.HandleFunc("POST /api/resources/links", s.handleCreateResourceLink)
		mux.HandleFunc("GET /api/resources/{id}", s.handleGetResource)
		mux.HandleFunc("GET /api/resources/{id}/content", s.handleDownloadResource)
		mux.HandleFunc("GET /api/workspaces/{id}/mounts", s.handleListWorkspaceMounts)
	}
	if s.broker != nil && s.internalRuntimeToken != "" {
		mux.HandleFunc("GET /internal/dsh/plugins", s.handleDSHSearchPlugins)
		mux.HandleFunc("POST /internal/dsh/resources/read", s.handleDSHReadResource)
		mux.HandleFunc("POST /internal/dsh/plugins/invoke", s.handleDSHInvokePlugin)
		// Compatibility alias for workers from before the Runtime Adapter split.
		mux.HandleFunc("POST /internal/dsh/work-step", s.handleRuntimeWorkStep)
		mux.HandleFunc("GET /internal/dsh/agents", s.handleDSHFindAgents)
		mux.HandleFunc("POST /internal/dsh/delegate", s.handleDSHDelegate)
		mux.HandleFunc("POST /internal/dsh/messages", s.handleDSHMessage)
		if s.requirements != nil {
			mux.HandleFunc("POST /internal/requirements", s.handleInternalCreateRequirement)
			mux.HandleFunc("POST /internal/requirement-threads/{id}/messages", s.handleInternalRequirementMessage)
		}
	}
	if s.organization != nil {
		mux.HandleFunc("GET /api/organization", s.handleOrganization)
		mux.HandleFunc("POST /api/departments", s.handleCreateDepartment)
		mux.HandleFunc("POST /api/positions", s.handleCreatePosition)
		mux.HandleFunc("POST /api/agent-profiles", s.handleCreateAgentProfile)
		mux.HandleFunc("PATCH /api/agent-profiles/{id}", s.handleUpdateAgentProfile)
		mux.HandleFunc("POST /api/agents/orbit-dev", s.handleCreateOrbitDevAgent)
		mux.HandleFunc("POST /api/agents/orbit-dev/tasks", s.handleCreateOrbitDevTask)
		mux.HandleFunc("GET /api/agent-directory/search", s.handleFindAgentProfiles)
		mux.HandleFunc("POST /api/assignments", s.handleCreateAssignment)
		mux.HandleFunc("POST /api/assignments/{id}/state", s.handleAssignmentState)
		mux.HandleFunc("POST /api/collaboration-threads", s.handleCreateThread)
		mux.HandleFunc("POST /api/collaboration-threads/{id}/messages", s.handleAppendMessage)
	}
	if s.codex != nil {
		mux.HandleFunc("GET /api/codex/status", s.handleCodexStatus)
	}
	if s.runtimes != nil {
		mux.HandleFunc("GET /api/runtimes", s.handleListRuntimeAdapters)
		mux.HandleFunc("GET /api/runtime-route", s.handlePreviewRuntimeRoute)
		if s.internalRuntimeToken != "" {
			mux.HandleFunc("POST /internal/runtime/execute", s.handleRuntimeWorkStep)
		}
	}
	if s.governance != nil {
		mux.HandleFunc("GET /api/policies", s.handlePolicies)
		mux.HandleFunc("POST /api/policies", s.handleCreatePolicy)
		mux.HandleFunc("GET /api/audit-events", s.handleAuditEvents)
		mux.HandleFunc("GET /api/usage", s.handleUsage)
		mux.HandleFunc("POST /api/work-runs/{id}/handoffs", s.handleCreateHandoff)
		mux.HandleFunc("POST /api/handoffs/{id}/accept", s.handleAcceptHandoff)
	}
	if s.business != nil {
		mux.HandleFunc("GET /api/home", s.handleHome)
		mux.HandleFunc("GET /api/business-tasks", s.handleListBusinessTasks)
		mux.HandleFunc("POST /api/business-tasks", s.handleCreateBusinessTask)
		mux.HandleFunc("GET /api/business-tasks/{id}", s.handleGetBusinessTask)
		mux.HandleFunc("GET /api/business-tasks/{id}/configuration", s.handleGetBusinessTaskConfiguration)
		mux.HandleFunc("PATCH /api/business-tasks/{id}/configuration", s.handleConfigureBusinessTask)
		mux.HandleFunc("POST /api/plugin-install-requests", s.handleRequestPluginInstall)
		mux.HandleFunc("GET /api/inbox", s.handleInbox)
		mux.HandleFunc("POST /api/inbox/{id}/complete", s.handleCompleteInbox)
	}
	if s.requirements != nil {
		mux.HandleFunc("GET /api/requirements", s.handleListRequirements)
		mux.HandleFunc("POST /api/requirements", s.handleCreateRequirement)
		mux.HandleFunc("GET /api/requirements/{id}", s.handleGetRequirement)
		mux.HandleFunc("GET /api/requirements/{id}/delivery", s.handleRequirementDelivery)
		mux.HandleFunc("POST /api/requirements/{id}/team/propose", s.handleProposeRequirementTeam)
		mux.HandleFunc("POST /api/requirements/{id}/clarification/retry", s.handleRetryRequirementClarification)
		mux.HandleFunc("POST /api/requirements/{id}/develop", s.handleStartRequirementDevelopment)
		if s.teamMemory != nil {
			mux.HandleFunc("GET /api/requirements/{id}/memory-pack", s.handlePreviewRequirementMemoryPack)
			mux.HandleFunc("POST /api/requirements/{id}/memory-candidates", s.handleCaptureRequirementMemory)
		}
		mux.HandleFunc("POST /api/requirement-threads/{id}/messages", s.handleRequirementMessage)
	}
	if s.teamMemory != nil {
		mux.HandleFunc("GET /api/team-memory", s.handleListTeamMemory)
		mux.HandleFunc("POST /api/team-memory/{id}/review", s.handleReviewTeamMemory)
	}
	mux.HandleFunc("GET /api/agents", s.handleListAgents)
	mux.HandleFunc("GET /api/agents/{id}", s.handleGetAgent)
	mux.HandleFunc("GET /api/agents/{id}/memory", s.handleGetAgentMemory)
	mux.HandleFunc("POST /api/agents/{id}/memory", s.handleWriteAgentMemory)
	if s.tasks != nil {
		mux.HandleFunc("GET /api/tasks", s.handleListTasks)
		mux.HandleFunc("POST /api/tasks", s.handleCreateTask)
		mux.HandleFunc("GET /api/tasks/{id}", s.handleGetTask)
		mux.HandleFunc("POST /api/tasks/{id}/pause", s.handlePauseTask)
		mux.HandleFunc("POST /api/tasks/{id}/resume", s.handleResumeTask)
	}
	if s.control != nil {
		mux.HandleFunc("GET /api/tenants", s.handleListTenants)
		mux.HandleFunc("POST /api/tenants", s.handleCreateTenant)
		mux.HandleFunc("GET /api/runtime/status", s.handleRuntimeStatus)
		mux.HandleFunc("GET /api/credentials", s.handleListCredentials)
		mux.HandleFunc("PUT /api/credentials/{provider}", s.handleUpsertCredential)
		mux.HandleFunc("DELETE /api/credentials/{provider}", s.handleDeleteCredential)
		mux.HandleFunc("POST /api/credentials/{provider}/test", s.handleTestCredential)
		mux.HandleFunc("GET /api/sessions", s.handleListSessions)
		mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
		mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
		mux.HandleFunc("POST /api/sessions/{id}/messages", s.handlePromptSession)
	}
	return corsMiddleware(securityMiddleware(mux))
}

func (s *Server) handleTestCredential(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	result, err := s.control.TestCredential(r.Context(), tenant, strings.TrimSpace(r.PathValue("provider")))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleListCredentials(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	credentials, err := s.control.ListCredentials(tenantID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"credentials": credentials, "count": len(credentials)})
}

func (s *Server) handleUpsertCredential(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	provider := strings.TrimSpace(r.PathValue("provider"))
	if provider == "" {
		writeError(w, http.StatusBadRequest, "provider is required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var req credential.UpsertRequest
	if err := decoder.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid credential payload: "+err.Error())
		return
	}
	metadata, err := s.control.UpsertCredential(r.Context(), tenantID, provider, req)
	if errors.Is(err, enterprise.ErrTenantNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, metadata)
}

func (s *Server) handleDeleteCredential(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	err := s.control.DeleteCredential(r.Context(), tenantID, strings.TrimSpace(r.PathValue("provider")))
	if errors.Is(err, credential.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTenants(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		tenantID, ok := s.requireTenant(w, r)
		if !ok {
			return
		}
		tenant, err := s.control.Tenant(tenantID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tenants": []*enterprise.Tenant{tenant}, "count": 1})
		return
	}
	tenants, err := s.control.ListTenants()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenants": tenants, "count": len(tenants)})
}

func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		session, ok := s.requireSession(w, r)
		if !ok {
			return
		}
		if session.User.Role != auth.RolePlatformAdmin {
			writeError(w, http.StatusForbidden, "platform administrator required")
			return
		}
	}
	var req enterprise.CreateTenantRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	tenant, err := s.control.CreateTenant(req)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, tenant)
}

func (s *Server) handleRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.control.RuntimeStatus(tenantID, r.URL.Query().Get("workspace_id")))
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	sessions, err := s.control.ListSessions(tenantID)
	if errors.Is(err, enterprise.ErrTenantNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions, "count": len(sessions)})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req enterprise.CreateSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	session, err := s.control.CreateSession(tenantID, req)
	if errors.Is(err, enterprise.ErrTenantNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, session)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	session, err := s.control.Session(tenantID, r.PathValue("id"))
	if errors.Is(err, enterprise.ErrSessionNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (s *Server) handlePromptSession(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req enterprise.PromptRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	result, err := s.control.Prompt(r.Context(), tenantID, r.PathValue("id"), req)
	if errors.Is(err, enterprise.ErrSessionNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if errors.Is(err, enterprise.ErrRuntimeUnavailable) {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) requireTenant(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.auth != nil {
		session, ok := s.requireSession(w, r)
		if !ok {
			return "", false
		}
		return session.User.TenantID, true
	}
	tenantID := strings.TrimSpace(r.Header.Get("X-Orbit-Tenant-ID"))
	if tenantID == "" {
		writeError(w, http.StatusUnauthorized, "X-Orbit-Tenant-ID header is required")
		return "", false
	}
	if _, err := s.control.Tenant(tenantID); errors.Is(err, enterprise.ErrTenantNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return "", false
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return "", false
	}
	return tenantID, true
}

func (s *Server) requireSession(w http.ResponseWriter, r *http.Request) (*auth.Session, bool) {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		writeError(w, http.StatusUnauthorized, "login required")
		return nil, false
	}
	session, err := s.auth.Authenticate(cookie.Value)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session expired; please log in again")
		return nil, false
	}
	return session, true
}

type authRequest struct {
	TenantID string    `json:"tenant_id"`
	Email    string    `json:"email"`
	Name     string    `json:"name"`
	Password string    `json:"password"`
	Role     auth.Role `json:"role"`
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	needs, err := s.auth.NeedsSetup()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	resp := map[string]any{"needs_setup": needs}
	if needs {
		tenants, _ := s.control.ListTenants()
		resp["tenants"] = tenants
	}
	writeJSON(w, 200, resp)
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var req authRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, 400, "invalid json")
		return
	}
	if _, err := s.control.Tenant(req.TenantID); err != nil {
		writeError(w, 404, "tenant not found")
		return
	}
	user, err := s.auth.Setup(req.TenantID, req.Email, req.Name, req.Password)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	token, session, err := s.auth.Login(req.Email, req.Password)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	s.setSessionCookie(w, r, token, session.ExpiresAt)
	writeJSON(w, 201, map[string]any{"user": user, "expires_at": session.ExpiresAt})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req authRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, 400, "invalid json")
		return
	}
	loginIdentity := strings.ToLower(strings.TrimSpace(req.Email)) + "|" + r.RemoteAddr
	if s.governance != nil {
		allowed, retry, err := s.governance.LoginAllowed(r.Context(), loginIdentity)
		if err != nil {
			writeError(w, 503, "login protection unavailable")
			return
		}
		if !allowed {
			w.Header().Set("Retry-After", fmt.Sprintf("%d", max(1, int(retry.Seconds()))))
			writeError(w, 429, "too many login attempts; try again later")
			return
		}
	}
	token, session, err := s.auth.Login(req.Email, req.Password)
	if err != nil {
		if s.governance != nil {
			_ = s.governance.RecordLogin(r.Context(), loginIdentity, false)
		}
		writeError(w, 401, "invalid email or password")
		return
	}
	if s.governance != nil {
		_ = s.governance.RecordLogin(r.Context(), loginIdentity, true)
	}
	s.setSessionCookie(w, r, token, session.ExpiresAt)
	writeJSON(w, 200, map[string]any{"user": session.User, "expires_at": session.ExpiresAt})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.CookieName); err == nil {
		s.auth.Logout(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(0, 0)})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tenant, _ := s.control.Tenant(session.User.TenantID)
	writeJSON(w, 200, map[string]any{"user": session.User, "tenant": tenant, "expires_at": session.ExpiresAt})
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: token, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: int(time.Until(expires).Seconds())})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if session.User.Role != auth.RolePlatformAdmin && session.User.Role != auth.RoleTenantAdmin {
		writeError(w, 403, "administrator required")
		return
	}
	tenantID := session.User.TenantID
	if session.User.Role == auth.RolePlatformAdmin && strings.TrimSpace(r.URL.Query().Get("tenant_id")) != "" {
		tenantID = r.URL.Query().Get("tenant_id")
	}
	users, err := s.auth.ListUsers(tenantID, false)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"users": users, "count": len(users)})
}

func (s *Server) handleAdminTenants(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if session.User.Role != auth.RolePlatformAdmin {
		writeError(w, http.StatusForbidden, "platform administrator required")
		return
	}
	tenants, err := s.control.ListTenants()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"tenants": tenants, "count": len(tenants)})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if session.User.Role != auth.RolePlatformAdmin && session.User.Role != auth.RoleTenantAdmin {
		writeError(w, 403, "administrator required")
		return
	}
	var req authRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeError(w, 400, "invalid json")
		return
	}
	tenantID := session.User.TenantID
	role := req.Role
	if session.User.Role == auth.RolePlatformAdmin && strings.TrimSpace(req.TenantID) != "" {
		tenantID = req.TenantID
	}
	if session.User.Role == auth.RoleTenantAdmin && role == auth.RolePlatformAdmin {
		writeError(w, 403, "cannot create platform administrator")
		return
	}
	if _, err := s.control.Tenant(tenantID); err != nil {
		writeError(w, 404, "tenant not found")
		return
	}
	user, err := s.auth.CreateUser(tenantID, req.Email, req.Name, req.Password, role)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, user)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	tasks, err := s.tasks.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tenantID != "" {
		filtered := tasks[:0]
		for _, task := range tasks {
			if task.TenantID == tenantID || (task.TenantID == "" && tenantID == "tenant_demo") {
				filtered = append(filtered, task)
			}
		}
		tasks = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "count": len(tasks)})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	var req agenttask.CreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	req.TenantID = tenantID
	task, err := s.tasks.Create(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	task, err := s.tasks.Get(r.PathValue("id"))
	if errors.Is(err, agenttask.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tenantID != "" && task.TenantID != tenantID && !(task.TenantID == "" && tenantID == "tenant_demo") {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handlePauseTask(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		tenantID, ok := s.requireTenant(w, r)
		if !ok {
			return
		}
		task, err := s.tasks.Get(r.PathValue("id"))
		if err != nil || (task.TenantID != tenantID && !(task.TenantID == "" && tenantID == "tenant_demo")) {
			writeError(w, 404, "task not found")
			return
		}
	}
	task, err := s.tasks.Pause(r.PathValue("id"))
	if errors.Is(err, agenttask.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleResumeTask(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		tenantID, ok := s.requireTenant(w, r)
		if !ok {
			return
		}
		task, err := s.tasks.Get(r.PathValue("id"))
		if err != nil || (task.TenantID != tenantID && !(task.TenantID == "" && tenantID == "tenant_demo")) {
			writeError(w, 404, "task not found")
			return
		}
	}
	task, err := s.tasks.Resume(r.PathValue("id"))
	if errors.Is(err, agenttask.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, task)
}

// corsMiddleware allows the two local Next.js origins to call the API with cookies.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "http://localhost:3000" || origin == "http://127.0.0.1:3000" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Add("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Idempotency-Key, X-Orbit-Timestamp, X-Orbit-Signature")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			origin := r.Header.Get("Origin")
			if origin != "" && origin != "http://localhost:3000" && origin != "http://127.0.0.1:3000" {
				writeError(w, http.StatusForbidden, "cross-origin state change rejected")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	runs := s.svc.ListRunsForTenant(r.Context(), tenantID, r.URL.Query().Get("agent_id"), 50)
	if s.control != nil && tenantID != "" {
		sessions, _ := s.control.ListSessions(tenantID)
		for _, session := range sessions {
			if agentID := r.URL.Query().Get("agent_id"); agentID != "" && session.AgentID != agentID {
				continue
			}
			runs = append(runs, sessionRunSummary(session))
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt > runs[j].StartedAt })
		if len(runs) > 50 {
			runs = runs[:50]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runs":  runs,
		"count": len(runs),
	})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing run id")
		return
	}
	if strings.HasPrefix(id, "dsh:") && s.control != nil && tenantID != "" {
		session, err := s.control.Session(tenantID, strings.TrimPrefix(id, "dsh:"))
		if err != nil {
			writeError(w, http.StatusNotFound, "run not found")
			return
		}
		spans := sessionSpans(session)
		writeJSON(w, http.StatusOK, map[string]any{"run_id": id, "spans": spans, "count": len(spans), "engine": "deepseek-harness"})
		return
	}
	spans := s.svc.GetByRunIDForTenant(r.Context(), tenantID, id)
	if len(spans) == 0 {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": id,
		"spans":  spans,
		"count":  len(spans),
	})
}

type createRunRequest struct {
	Intent      json.RawMessage `json:"intent"`
	AutoApprove bool            `json:"auto_approve"`
}

func (s *Server) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	var req createRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if len(req.Intent) == 0 {
		writeError(w, http.StatusBadRequest, "intent is required")
		return
	}
	in, err := intent.Validate(req.Intent)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if tenantID != "" && in.Context.TenantID != tenantID {
		writeError(w, http.StatusForbidden, "intent tenant_id must match the logged-in tenant")
		return
	}
	root, runErr := s.svc.Run(r.Context(), in, req.AutoApprove)
	resp := map[string]any{
		"run_id": in.Context.RunID,
		"root":   root,
		"spans":  s.svc.GetByRunIDForTenant(r.Context(), tenantID, in.Context.RunID),
	}
	if runErr != nil {
		resp["error"] = runErr.Error()
		writeJSON(w, http.StatusOK, resp) // 200 with error in body — caller can show trace + reason
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

// listSkills is a tiny endpoint that returns the registered skills as JSON.
// The Gateway itself isn't serializable, so we return names + side effect levels.
type skillDTO struct {
	Name       string `json:"name"`
	SideEffect string `json:"side_effect"`
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	if s.registry != nil {
		tenantID, ok := s.requireTenant(w, r)
		if !ok {
			return
		}
		items, err := s.registry.List(tenantID, "")
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"skills": items, "count": len(items)})
		return
	}
	// Reuse the in-memory gateway by enumerating known skills.
	// Phase 0: hardcoded list. Phase 1: read from Registry metadata.
	known := []skillDTO{
		{Name: "http.fetch", SideEffect: "external"},
		{Name: "warehouse.query", SideEffect: "read"},
		{Name: "pdf.read", SideEffect: "read"},
		{Name: "brief.write", SideEffect: "write"},
		{Name: "web.search", SideEffect: "external"},
		{Name: "slack.post", SideEffect: "external"},
		{Name: "notion.append", SideEffect: "destructive"},
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": known})
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	agents := s.svc.ListAgentsForTenant(r.Context(), tenantID)
	agents = s.mergeSessionAgents(tenantID, agents)
	writeJSON(w, http.StatusOK, map[string]any{
		"agents": agents,
		"count":  len(agents),
	})
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing agent id")
		return
	}
	var v *service.AgentView
	for _, candidate := range s.mergeSessionAgents(tenantID, s.svc.ListAgentsForTenant(r.Context(), tenantID)) {
		if candidate.AgentID == id {
			copy := candidate
			v = &copy
			break
		}
	}
	if v == nil {
		writeError(w, http.StatusNotFound, service.ErrAgentNotFound.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleGetAgentMemory(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing agent id")
		return
	}
	found := false
	for _, candidate := range s.mergeSessionAgents(tenantID, s.svc.ListAgentsForTenant(r.Context(), tenantID)) {
		if candidate.AgentID == id {
			found = true
			break
		}
	}
	if !found {
		writeError(w, 404, "agent not found")
		return
	}
	records := s.svc.GetMemoryForTenant(r.Context(), tenantID, id)
	counts := s.svc.CountMemoryByStateForTenant(r.Context(), tenantID, id)
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":       id,
		"records":        records,
		"count":          len(records),
		"count_by_state": counts,
		"isolation_note": "per-agent hard isolation: only this agent can read these records",
	})
}

type writeMemoryRequest struct {
	Content   string `json:"content"`
	SourceRun string `json:"source_run"`
}

func (s *Server) handleWriteAgentMemory(w http.ResponseWriter, r *http.Request) {
	tenantID := ""
	if s.auth != nil {
		var ok bool
		tenantID, ok = s.requireTenant(w, r)
		if !ok {
			return
		}
	}
	target := r.PathValue("id")
	if target == "" {
		writeError(w, http.StatusBadRequest, "missing agent id")
		return
	}
	caller := r.Header.Get("X-Actor-AgentID")
	if caller == "" {
		writeError(w, http.StatusUnauthorized, "X-Actor-AgentID header required (agent self-writes only)")
		return
	}
	if caller != target {
		writeError(w, http.StatusForbidden, "X-Actor-AgentID must equal path {id} (no impersonation)")
		return
	}
	var req writeMemoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	record, err := s.svc.WriteMemoryForTenant(r.Context(), tenantID, caller, target, req.Content, req.SourceRun)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrEmptyMemory):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, service.ErrContentTooShort):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, service.ErrForbiddenWrite):
			writeError(w, http.StatusForbidden, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"record":         record,
		"isolation_note": "written by agent itself; visible only to that agent",
	})
}

func sessionState(state enterprise.SessionState) span.State {
	switch state {
	case enterprise.SessionIdle:
		return span.StateDone
	case enterprise.SessionFailed, enterprise.SessionUnavailable:
		return span.StateFailed
	case enterprise.SessionRunning:
		return span.StateToolExecuting
	case enterprise.SessionStarting:
		return span.StateContextReady
	default:
		return span.StateCreated
	}
}

func sessionRunSummary(session *enterprise.Session) service.RunSummary {
	latency := int(session.UpdatedAt.Sub(session.CreatedAt).Milliseconds())
	if latency < 0 {
		latency = 0
	}
	return service.RunSummary{RunID: "dsh:" + session.ID, AgentID: session.AgentID, Tool: "deepseek-harness", IntentText: session.Title,
		State: sessionState(session.State), LatencyMS: latency, StartedAt: session.CreatedAt.Format(time.RFC3339), FinishedAt: session.UpdatedAt.Format(time.RFC3339), ErrorText: session.Error}
}

func sessionSpans(session *enterprise.Session) []*span.Span {
	input, _ := json.Marshal(map[string]any{"engine": "deepseek-harness", "session_id": session.ID, "tenant_id": session.TenantID,
		"workspace_id": session.WorkspaceID, "agent_id": session.AgentID, "title": session.Title, "model": session.Model})
	finished := session.UpdatedAt
	out := []*span.Span{{ID: "dsh_root_" + session.ID, RunID: "dsh:" + session.ID, Kind: "dsh.session", State: sessionState(session.State),
		Input: input, StartedAt: session.CreatedAt, UpdatedAt: session.UpdatedAt, FinishedAt: &finished, Error: session.Error}}
	for _, event := range session.Events {
		eventInput, _ := json.Marshal(map[string]any{"seq": event.Seq, "runtime_seq": event.RuntimeSeq, "type": event.Type})
		recorded := event.RecordedAt
		out = append(out, &span.Span{ID: fmt.Sprintf("dsh_%s_%d", session.ID, event.Seq), RunID: "dsh:" + session.ID,
			ParentSpanID: stringPointer("dsh_root_" + session.ID), Kind: "dsh." + event.Type, State: span.StateDone, Input: eventInput,
			Output: event.Data, StartedAt: recorded, UpdatedAt: recorded, FinishedAt: &recorded})
	}
	return out
}

func stringPointer(value string) *string { return &value }

func (s *Server) mergeSessionAgents(tenantID string, agents []service.AgentView) []service.AgentView {
	if tenantID == "" {
		return agents
	}
	index := map[string]int{}
	for i := range agents {
		index[agents[i].AgentID] = i
	}
	if s.organization != nil {
		if snapshot, err := s.organization.Snapshot(tenantID); err == nil {
			positions := map[string]string{}
			for _, position := range snapshot.Positions {
				positions[position.ID] = position.Name
			}
			for _, profile := range snapshot.Agents {
				if _, exists := index[profile.ID]; exists {
					continue
				}
				description := positions[profile.PositionID]
				if description == "" {
					description = "岗位 Agent"
				}
				agents = append(agents, service.AgentView{AgentID: profile.ID, Name: profile.Name, Description: description, Status: profile.Status})
				index[profile.ID] = len(agents) - 1
			}
		}
	}
	if s.works != nil {
		if runs, err := s.works.ListRuns(tenantID, ""); err == nil {
			for _, run := range runs {
				idx, ok := index[run.OwnerAgentID]
				if !ok {
					agents = append(agents, service.AgentView{AgentID: run.OwnerAgentID, Name: run.OwnerAgentID, Description: "Work Owner Agent", Status: "active"})
					idx = len(agents) - 1
					index[run.OwnerAgentID] = idx
				}
				view := &agents[idx]
				view.Runs.Total++
				switch run.State {
				case work.RunCompleted:
					view.Runs.Done++
				case work.RunFailed, work.RunCancelled:
					view.Runs.Failed++
				case work.RunAwaitingApproval:
					view.Runs.AwaitingApproval++
				default:
					view.Runs.InProgress++
					view.InFlightRunID = "work:" + run.ID
				}
				stamp := run.UpdatedAt.Format(time.RFC3339)
				if stamp > view.LastActive {
					view.LastActive = stamp
				}
			}
		}
	}
	if s.control == nil {
		sort.Slice(agents, func(i, j int) bool { return agents[i].AgentID < agents[j].AgentID })
		return agents
	}
	sessions, err := s.control.ListSessions(tenantID)
	if err != nil {
		return agents
	}
	for _, session := range sessions {
		idx, ok := index[session.AgentID]
		if !ok {
			agents = append(agents, service.AgentView{AgentID: session.AgentID, Name: session.AgentID, Description: "DeepSeek Harness Agent", Status: "active"})
			idx = len(agents) - 1
			index[session.AgentID] = idx
		}
		v := &agents[idx]
		v.Runs.Total++
		switch state := sessionState(session.State); state {
		case span.StateDone:
			v.Runs.Done++
		case span.StateFailed:
			v.Runs.Failed++
		default:
			v.Runs.InProgress++
			v.InFlightRunID = "dsh:" + session.ID
			v.InFlightState = state
			v.InFlightAgeSec = int(time.Since(session.UpdatedAt).Seconds())
		}
		stamp := session.UpdatedAt.Format(time.RFC3339)
		if stamp > v.LastActive {
			v.LastActive = stamp
		}
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].AgentID < agents[j].AgentID })
	return agents
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Can't really recover here.
		_ = errors.New("encode: " + err.Error())
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "status": strings.ToLower(http.StatusText(status))})
}
