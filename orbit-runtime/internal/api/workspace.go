package api

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"orbit-runtime/internal/workspace"
)

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	_, _ = s.workspace.EnsureDefault(r.Context(), tenant)
	items, err := s.workspace.ListWorkspaces(r.Context(), tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"workspaces": items, "count": len(items)})
}
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req workspace.Workspace
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if req.Kind == "agent" && req.OwnerAgentID == "" {
		req.OwnerAgentID = session.User.ID
	}
	item, err := s.workspace.CreateWorkspace(r.Context(), session.User.TenantID, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleListResources(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.workspace.ListResources(r.Context(), tenant, r.URL.Query().Get("workspace_id"))
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"resources": items, "count": len(items)})
}
func (s *Server) handleUploadResource(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 26<<20)
	if err := r.ParseMultipartForm(26 << 20); err != nil {
		writeError(w, 400, "invalid upload: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, 400, "file is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (25<<20)+1))
	if err != nil || len(data) > 25<<20 {
		writeError(w, 413, "file exceeds 25 MiB")
		return
	}
	media := header.Header.Get("Content-Type")
	if media == "" {
		media = mime.TypeByExtension(filepath.Ext(header.Filename))
	}
	item, err := s.workspace.PutResource(r.Context(), session.User.TenantID, r.FormValue("workspace_id"), header.Filename, media, "file.upload", session.User.ID, data)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleCreateResourceLink(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		Name        string `json:"name"`
		URL         string `json:"url"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.workspace.CreateLink(r.Context(), session.User.TenantID, req.WorkspaceID, req.Name, req.URL, session.User.ID)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleGetResource(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.workspace.Resource(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "resource not found")
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleDownloadResource(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.workspace.Resource(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "resource not found")
		return
	}
	data, media, err := s.workspace.ReadResource(r.Context(), tenant, item.ID)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", strings.ReplaceAll(item.Name, "\"", "")))
	w.WriteHeader(200)
	_, _ = w.Write(data)
}
func (s *Server) handleListWorkspaceMounts(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.workspace.ListMounts(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"mounts": items})
}
