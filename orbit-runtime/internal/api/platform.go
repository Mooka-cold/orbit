package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"orbit-runtime/internal/auth"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/registry"
	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/work"
	"orbit-runtime/internal/workspace"
)

func (s *Server) handleListWorks(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.works.ListWorks(tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"works": items, "count": len(items)})
}
func (s *Server) handleCreateWorkDraft(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req work.CreateDraftRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.works.CreateDraft(tenant, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	if s.control != nil {
		if planned, sessionID, planErr := s.planWorkDraft(r.Context(), tenant, req.Prompt); planErr == nil && len(planned) > 0 {
			item, _ = s.works.Update(tenant, item.ID, work.UpdateRequest{Steps: &planned, PlanningSessionID: &sessionID})
		}
	}
	writeJSON(w, 201, item)
}

func (s *Server) planWorkDraft(ctx context.Context, tenant, prompt string) ([]work.StepDefinition, string, error) {
	session, err := s.control.CreateSession(tenant, enterprise.CreateSessionRequest{Title: "Work draft planner", WorkspaceID: "workspace_default", AgentID: "agent_work_planner"})
	if err != nil {
		return nil, "", err
	}
	instruction := `Plan an Orbit business workflow. First call orbit_search_plugins for relevant source, skill, renderer, and sink capabilities. Return ONLY a JSON object {"steps":[{"id":"snake_case","name":"short name","kind":"agent|skill|approval|delivery","skill":"exact plugin name or empty","instructions":"specific outcome"}]}. Include a human approval before any external delivery. Goal: ` + prompt
	result, err := s.control.Prompt(ctx, tenant, session.ID, enterprise.PromptRequest{Content: instruction})
	if err != nil {
		return nil, session.ID, err
	}
	raw := strings.TrimSpace(result.Response)
	start, end := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, session.ID, errors.New("DSH planner returned no JSON")
	}
	var payload struct {
		Steps []work.StepDefinition `json:"steps"`
	}
	if err = json.Unmarshal([]byte(raw[start:end+1]), &payload); err != nil {
		return nil, session.ID, err
	}
	if len(payload.Steps) == 0 || len(payload.Steps) > 20 {
		return nil, session.ID, errors.New("DSH planner returned an invalid step count")
	}
	for i := range payload.Steps {
		if payload.Steps[i].ID == "" || payload.Steps[i].Name == "" {
			return nil, session.ID, errors.New("DSH planner returned an incomplete step")
		}
		switch payload.Steps[i].Kind {
		case work.StepAgent, work.StepSkill, work.StepApproval, work.StepDelivery:
		default:
			return nil, session.ID, errors.New("DSH planner returned an invalid step kind")
		}
	}
	return compileWorkPlan(payload.Steps), session.ID, nil
}

func compileWorkPlan(planned []work.StepDefinition) []work.StepDefinition {
	canonical := map[string]work.StepDefinition{}
	for _, step := range planned {
		switch step.Skill {
		case "file.upload", "url.fetch", "http.request", "csv.read":
			if _, ok := canonical["load_sales"]; !ok {
				step.ID = "load_sales"
				step.Kind = work.StepSkill
				step.Skill = "csv.read"
				canonical["load_sales"] = step
			}
		case "sales.anomaly":
			step.ID = "analyze"
			step.Kind = work.StepAgent
			canonical["analyze"] = step
		case "table.render", "markdown.write", "csv.write", "artifact.store":
			if _, ok := canonical["report"]; !ok {
				step.ID = "report"
				step.Kind = work.StepSkill
				step.Skill = "csv.write"
				canonical["report"] = step
			}
		case "webhook.send":
			step.ID = "deliver"
			step.Kind = work.StepDelivery
			canonical["deliver"] = step
		}
		if step.Kind == work.StepApproval {
			step.ID = "approve"
			step.Skill = ""
			canonical["approve"] = step
		}
		if step.Kind == work.StepDelivery {
			step.ID = "deliver"
			step.Skill = "webhook.send"
			canonical["deliver"] = step
		}
	}
	fallback := workStepsForCompilation()
	out := make([]work.StepDefinition, 0, len(fallback))
	for _, step := range fallback {
		if selected, ok := canonical[step.ID]; ok {
			if selected.Name == "" {
				selected.Name = step.Name
			}
			out = append(out, selected)
		} else {
			out = append(out, step)
		}
	}
	return out
}
func workStepsForCompilation() []work.StepDefinition {
	return []work.StepDefinition{{ID: "load_sales", Name: "读取销售数据", Kind: work.StepSkill, Skill: "csv.read", Instructions: "读取并校验销售 CSV"}, {ID: "analyze", Name: "识别经营异常", Kind: work.StepAgent, Skill: "sales.anomaly", Instructions: "比较昨日销售额与历史均值并保留证据"}, {ID: "report", Name: "生成经营日报", Kind: work.StepSkill, Skill: "csv.write", Instructions: "生成表格、Markdown 与 CSV Artifact"}, {ID: "approve", Name: "负责人审批", Kind: work.StepApproval, Instructions: "确认结果后才允许外部投递"}, {ID: "deliver", Name: "投递结果", Kind: work.StepDelivery, Skill: "webhook.send", Instructions: "使用幂等键投递结果"}}
}
func (s *Server) handleGetWork(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.works.Work(tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "work not found")
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleUpdateWork(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req work.UpdateRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.works.Update(tenant, r.PathValue("id"), req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handlePublishWork(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.works.Publish(tenant, r.PathValue("id"))
	if errors.Is(err, work.ErrNotFound) {
		writeError(w, 404, "work not found")
		return
	}
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	if s.inlineWorkExecution {
		go s.workManager.Execute(context.Background(), tenant, item.ID)
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleListWorkRuns(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.works.ListRuns(tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"runs": items, "count": len(items)})
}

func (s *Server) handleListAllWorkRuns(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.works.ListRuns(tenant, "")
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	if agentID := r.URL.Query().Get("agent_id"); agentID != "" {
		filtered := items[:0]
		for _, item := range items {
			if item.OwnerAgentID == agentID {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	writeJSON(w, 200, map[string]any{"runs": items, "count": len(items)})
}

func (s *Server) handleCreateTrigger(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req work.CreateTriggerRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	trigger, secret, err := s.works.CreateTrigger(tenant, r.PathValue("id"), req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	response := map[string]any{"trigger": trigger}
	if secret != "" {
		response["secret"] = secret
		response["webhook_path"] = "/api/triggers/webhook/" + trigger.ID
	}
	writeJSON(w, 201, response)
}

func (s *Server) handleWebhookTrigger(w http.ResponseWriter, r *http.Request) {
	route, err := s.works.ResolveWebhook(r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "webhook trigger not found")
		return
	}
	timestamp := r.Header.Get("X-Orbit-Timestamp")
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || time.Since(time.Unix(unix, 0)).Abs() > 5*time.Minute {
		writeError(w, 401, "invalid or expired webhook timestamp")
		return
	}
	idempotency := r.Header.Get("Idempotency-Key")
	if idempotency == "" {
		writeError(w, 400, "Idempotency-Key header required")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeError(w, 400, "invalid webhook body")
		return
	}
	key, err := hex.DecodeString(route.KeyHash)
	if err != nil {
		writeError(w, 500, "invalid webhook key")
		return
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	provided := r.Header.Get("X-Orbit-Signature")
	if !hmac.Equal([]byte(want), []byte(provided)) {
		writeError(w, 401, "invalid webhook signature")
		return
	}
	run, err := s.works.CreateRun(route.TenantID, route.WorkID, work.StartRunRequest{Input: body, IdempotencyKey: idempotency, TriggerType: "webhook"})
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	if s.inlineWorkExecution {
		go s.workManager.Execute(context.Background(), route.TenantID, run.ID)
	}
	writeJSON(w, 202, run)
}
func (s *Server) handleStartWorkRun(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req work.StartRunRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.works.CreateRun(tenant, r.PathValue("id"), req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	if s.inlineWorkExecution {
		go s.workManager.Execute(context.Background(), tenant, item.ID)
	}
	writeJSON(w, 202, item)
}
func (s *Server) handleGetWorkRun(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.works.Run(tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "work run not found")
		return
	}
	var approval any
	if item.ApprovalID != "" {
		approval, _ = s.works.Approval(tenant, item.ApprovalID)
	}
	checkpoints := []work.RunCheckpoint{}
	if recorder, ok := s.works.(work.ExecutionRecorder); ok {
		checkpoints, _ = recorder.ListCheckpoints(tenant, item.ID)
	}
	writeJSON(w, 200, map[string]any{"run": item, "approval": approval, "checkpoints": checkpoints})
}
func (s *Server) handleCancelWorkRun(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.workManager.Cancel(tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleRetryWorkRun(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	item, err := s.workManager.Retry(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	identity, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tenant := identity.User.TenantID
	var req work.DecideRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	// New team deliveries cannot be accepted through a generic approval API
	// unless the same evidence gates shown in the requirement room are satisfied.
	if candidate, lookupErr := s.works.Approval(tenant, r.PathValue("id")); lookupErr == nil {
		if run, runErr := s.works.Run(tenant, candidate.RunID); runErr == nil {
			var input struct {
				Schema string `json:"delivery_schema"`
			}
			_ = json.Unmarshal(run.Input, &input)
			if input.Schema == deliverySchema {
				if req.Decision == "approved" && !deliveryReady(run) {
					writeError(w, 409, "开发、测试或独立审查证据尚未满足验收条件")
					return
				}
				if req.Decision == "rejected" && strings.TrimSpace(req.Note) == "" {
					writeError(w, 422, "请说明需要修正的问题")
					return
				}
			}
		}
	}
	approval, run, err := s.workManager.ResumeAfterApproval(r.Context(), tenant, r.PathValue("id"), req)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	if s.inlineWorkExecution && approval.State == "approved" {
		go s.workManager.Execute(context.Background(), tenant, run.ID)
	}
	if s.requirements != nil {
		if id := requirementIDFromRun(run); id != "" {
			if detail, detailErr := s.requirements.Detail(r.Context(), tenant, id); detailErr == nil {
				actor, name := identity.User.ID, identity.User.Name
				payload, _ := json.Marshal(map[string]any{"approval_id": approval.ID, "run_id": run.ID, "decision": approval.State})
				_, _ = s.requirements.AppendMessage(r.Context(), tenant, detail.Thread.ID, requirement.Message{Type: "decision.recorded", SenderType: "human", SenderID: actor, SenderName: name, Content: "开发交付验收：" + approval.State + "。" + req.Note, IdempotencyKey: "approval:" + approval.ID, Payload: payload})
			}
		}
	}
	if approval.State == "approved" && s.teamMemory != nil && s.requirements != nil {
		if requirementID := requirementIDFromRun(run); requirementID != "" {
			if detail, detailErr := s.requirements.Detail(r.Context(), tenant, requirementID); detailErr == nil {
				if _, captureErr := s.captureRequirementCandidates(r.Context(), tenant, detail, run, approval, "human-review"); captureErr != nil {
					s.log.Warn("team-memory.capture", "requirement_id", requirementID, "run_id", run.ID, "error", captureErr)
				}
			} else {
				s.log.Warn("team-memory.requirement", "requirement_id", requirementID, "run_id", run.ID, "error", detailErr)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"approval": approval, "run": run})
}

func (s *Server) handleDownloadArtifact(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	if s.artifactStore == nil {
		writeError(w, 503, "artifact store unavailable")
		return
	}
	runs, err := s.works.ListRuns(tenant, "")
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	var found *work.Artifact
	for _, run := range runs {
		for index := range run.Artifacts {
			if run.Artifacts[index].ID == r.PathValue("id") {
				artifact := run.Artifacts[index]
				found = &artifact
				break
			}
		}
	}
	if found == nil {
		writeError(w, 404, "artifact not found")
		return
	}
	reader, err := s.artifactStore.Get(r.Context(), found.Path)
	if err != nil {
		writeError(w, 404, "artifact object not found")
		return
	}
	defer reader.Close()
	w.Header().Set("Content-Type", found.MediaType)
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.QueryEscape(found.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, reader)
}

func (s *Server) handleSearchSkills(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.registry.List(tenant, r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"skills": items, "count": len(items), "selection": "permission-filtered then health/risk ranked"})
}
func (s *Server) handleUpsertSkill(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if session.User.Role != auth.RolePlatformAdmin && session.User.Role != auth.RoleTenantAdmin {
		writeError(w, 403, "administrator required")
		return
	}
	var manifest registry.Manifest
	if err := decodeBody(w, r, &manifest); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.registry.Upsert(tenant, manifest)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}

type capabilityRequest struct {
	RunID     string          `json:"run_id"`
	Skill     string          `json:"skill"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *Server) handleIssueCapability(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req capabilityRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if req.RunID == "" || req.Skill == "" {
		writeError(w, 422, "run_id and skill required")
		return
	}
	token, err := s.registry.IssueCapability(registry.CapabilityClaims{TenantID: tenant, RunID: req.RunID, Skill: req.Skill, PolicyVersion: "v1", ExpiresAt: time.Now().UTC().Add(5 * time.Minute)}, req.Arguments)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"capability": token, "expires_in_seconds": 300})
}

func (s *Server) handleOrganization(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	snapshot, err := s.organization.Snapshot(tenant)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, snapshot)
}
func (s *Server) handleCreateDepartment(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.CreateDepartment(tenant, req.Name)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleCreatePosition(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req organization.Position
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.CreatePosition(tenant, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleCreateAgentProfile(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req organization.AgentProfile
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.CreateAgent(tenant, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	if s.workspace != nil {
		workspaceID := "agent_" + item.ID
		if _, err := s.workspace.CreateWorkspace(r.Context(), tenant, workspace.Workspace{ID: workspaceID, Name: item.Name + " 工作空间", Kind: "agent", OwnerAgentID: item.ID}); err != nil {
			writeError(w, 500, "agent created but workspace provisioning failed: "+err.Error())
			return
		}
		_, _ = s.workspace.CreateMount(r.Context(), tenant, workspace.Mount{WorkspaceID: workspaceID, AgentID: item.ID, Access: "write", MountPath: "/workspace"})
		_, _ = s.workspace.CreateMount(r.Context(), tenant, workspace.Mount{WorkspaceID: "workspace_default", AgentID: item.ID, Access: "read", MountPath: "/company"})
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleUpdateAgentProfile(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req organization.AgentProfile
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.UpdateAgent(tenant, r.PathValue("id"), req)
	if errors.Is(err, organization.ErrNotFound) {
		writeError(w, 404, "agent not found")
		return
	}
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleFindAgentProfiles(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	items, err := s.organization.FindAgents(tenant, r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"agents": items, "count": len(items), "ranking": "permissions, load, success rate"})
}
func (s *Server) handleCreateAssignment(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req organization.Assignment
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.CreateAssignment(tenant, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleAssignmentState(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		State string `json:"state"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.UpdateAssignment(tenant, r.PathValue("id"), req.State)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, item)
}
func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req organization.Thread
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.CreateThread(tenant, req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}
func (s *Server) handleAppendMessage(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	var req organization.Message
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	item, err := s.organization.AppendMessage(tenant, r.PathValue("id"), req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}

func decodeBody(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("invalid request: " + err.Error())
	}
	return nil
}
