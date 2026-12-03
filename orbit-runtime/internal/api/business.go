package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"orbit-runtime/internal/auth"
	"orbit-runtime/internal/business"
)

func (s *Server) businessIdentity(w http.ResponseWriter, r *http.Request) (string, string, string, bool, bool) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return "", "", "", false, false
	}
	admin := session.User.Role == auth.RolePlatformAdmin || session.User.Role == auth.RoleTenantAdmin
	return session.User.TenantID, session.User.ID, string(session.User.Role), admin, true
}

func (s *Server) reconcileBusiness(w http.ResponseWriter, r *http.Request, tenant string) bool {
	if err := s.business.Reconcile(r.Context(), tenant); err != nil {
		writeError(w, http.StatusServiceUnavailable, "任务视图暂时不可用: "+err.Error())
		return false
	}
	return true
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	tenant, user, role, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	if !s.reconcileBusiness(w, r, tenant) {
		return
	}
	home, err := s.business.Home(r.Context(), tenant, user, role, admin)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, home)
}

func (s *Server) handleListBusinessTasks(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	if !s.reconcileBusiness(w, r, tenant) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.business.List(r.Context(), tenant, user, admin, strings.TrimSpace(r.URL.Query().Get("status")), limit)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"tasks": items, "count": len(items)})
}

func (s *Server) handleCreateBusinessTask(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, _, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	var req business.CreateTaskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, 400, "请求内容无效")
		return
	}
	item, err := s.business.Create(r.Context(), tenant, user, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}

func (s *Server) handleGetBusinessTask(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	if !s.reconcileBusiness(w, r, tenant) {
		return
	}
	item, err := s.business.Detail(r.Context(), tenant, user, admin, r.PathValue("id"))
	if errors.Is(err, business.ErrNotFound) {
		writeError(w, 404, "任务不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, item)
}

func (s *Server) handleGetBusinessTaskConfiguration(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	task, err := s.business.Task(r.Context(), tenant, user, admin, r.PathValue("id"))
	if errors.Is(err, business.ErrNotFound) {
		writeError(w, 404, "任务不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	required, missing := s.taskPluginReadiness(tenant, task, task.OutputStatus)
	writeJSON(w, 200, business.ConfigurationResult{Task: task, RequiredPlugins: required, MissingPlugins: missing, Ready: len(missing) == 0})
}

func (s *Server) handleConfigureBusinessTask(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	current, err := s.business.Task(r.Context(), tenant, user, admin, id)
	if errors.Is(err, business.ErrNotFound) {
		writeError(w, 404, "任务不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	var req business.ConfigureTaskRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
		writeError(w, 400, "配置内容无效")
		return
	}
	required, missing := s.taskPluginReadiness(tenant, current, req.Output)
	req.MissingPlugins = missing
	item, err := s.business.Configure(r.Context(), tenant, user, admin, id, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, business.ConfigurationResult{Task: item, RequiredPlugins: required, MissingPlugins: missing, Ready: len(missing) == 0})
}

func (s *Server) taskPluginReadiness(tenant string, task *business.Task, output json.RawMessage) ([]string, []string) {
	goal := strings.ToLower(task.Title + " " + task.Objective + " " + string(output))
	required := []string{"manual.form"}
	if strings.Contains(goal, "微信") || strings.Contains(goal, "wechat") {
		required = append(required, "wechat.official.publish")
	} else if strings.Contains(goal, "webhook") {
		required = append(required, "webhook.send")
	} else {
		required = append(required, "artifact.store")
	}
	available := map[string]bool{}
	if s.registry != nil {
		if items, err := s.registry.List(tenant, ""); err == nil {
			for _, item := range items {
				if item.Health == "healthy" {
					available[item.Name] = true
				}
			}
		}
	}
	missing := []string{}
	for _, name := range required {
		if !available[name] {
			missing = append(missing, name)
		}
	}
	return required, missing
}

func (s *Server) handleRequestPluginInstall(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	var req struct {
		TaskID       string          `json:"task_id"`
		PluginName   string          `json:"plugin_name"`
		Reason       string          `json:"reason"`
		Requirements json.RawMessage `json:"requirements"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, 400, "接入申请内容无效")
		return
	}
	item, err := s.business.RequestPlugin(r.Context(), tenant, user, admin, strings.TrimSpace(req.TaskID), strings.TrimSpace(req.PluginName), req.Reason, req.Requirements)
	if errors.Is(err, business.ErrNotFound) {
		writeError(w, 404, "关联任务不存在")
		return
	}
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}

func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	if !s.reconcileBusiness(w, r, tenant) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.business.Inbox(r.Context(), tenant, user, admin, strings.TrimSpace(r.URL.Query().Get("state")), limit)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) handleCompleteInbox(w http.ResponseWriter, r *http.Request) {
	tenant, user, _, admin, ok := s.businessIdentity(w, r)
	if !ok {
		return
	}
	err := s.business.CompleteInbox(r.Context(), tenant, user, admin, r.PathValue("id"))
	if errors.Is(err, business.ErrNotFound) {
		writeError(w, 404, "待办不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
