package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/teammemory"
)

func (s *Server) handleListRequirements(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.requirements.List(r.Context(), session.User.TenantID, limit)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"requirements": items, "count": len(items)})
}

func (s *Server) handleInternalCreateRequirement(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input struct {
		TenantID    string                    `json:"tenant_id"`
		AgentID     string                    `json:"agent_id"`
		AgentName   string                    `json:"agent_name"`
		Requirement requirement.CreateRequest `json:"requirement"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&input); err != nil {
		writeError(w, 400, "需求内容无效")
		return
	}
	input.TenantID = strings.TrimSpace(input.TenantID)
	input.AgentID = strings.TrimSpace(input.AgentID)
	input.AgentName = strings.TrimSpace(input.AgentName)
	if input.TenantID == "" || input.AgentID == "" {
		writeError(w, 422, "tenant_id and agent_id required")
		return
	}
	if input.AgentName == "" {
		input.AgentName = input.AgentID
	}
	if strings.TrimSpace(input.Requirement.Title) == "" {
		input.Requirement.Title = requirementTitle(input.Requirement.Objective)
	}
	item, err := s.requirements.Create(r.Context(), input.TenantID, input.AgentID, input.AgentName, "agent", input.Requirement)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	_ = s.requirements.InviteAgent(r.Context(), input.TenantID, item.Requirement.ID, input.AgentID, input.AgentName, "需求发起与跟进")
	item, _ = s.requirements.Detail(r.Context(), input.TenantID, item.Requirement.ID)
	writeJSON(w, 201, item)
}

func (s *Server) handleInternalRequirementMessage(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeDSH(w, r) {
		return
	}
	var input struct {
		TenantID       string          `json:"tenant_id"`
		AgentID        string          `json:"agent_id"`
		AgentName      string          `json:"agent_name"`
		Type           string          `json:"type"`
		Content        string          `json:"content"`
		IdempotencyKey string          `json:"idempotency_key"`
		Payload        json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&input); err != nil {
		writeError(w, 400, "消息内容无效")
		return
	}
	if input.TenantID == "" || input.AgentID == "" {
		writeError(w, 422, "tenant_id and agent_id required")
		return
	}
	if input.AgentName == "" {
		input.AgentName = input.AgentID
	}
	item, err := s.requirements.AppendMessage(r.Context(), input.TenantID, r.PathValue("id"), requirement.Message{Type: input.Type, SenderType: "agent", SenderID: input.AgentID, SenderName: input.AgentName, Content: input.Content, IdempotencyKey: input.IdempotencyKey, Payload: input.Payload})
	if errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "需求群不存在")
		return
	}
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 201, item)
}

func (s *Server) handleCreateRequirement(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req requirement.CreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
		writeError(w, 400, "需求内容无效")
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		req.Title = requirementTitle(req.Objective)
	}
	item, err := s.requirements.Create(r.Context(), session.User.TenantID, session.User.ID, session.User.Name, "human", req)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	// A requirement Agent is invited immediately when the tenant has one.
	if s.organization != nil {
		if agents, findErr := s.organization.FindAgents(session.User.TenantID, "orbit_pm_agent"); findErr == nil && len(agents) > 0 {
			_ = s.requirements.InviteAgent(r.Context(), session.User.TenantID, item.Requirement.ID, agents[0].ID, agents[0].Name, "需求澄清与协作组织")
			item, _ = s.requirements.Detail(r.Context(), session.User.TenantID, item.Requirement.ID)
		}
	}
	writeJSON(w, 201, item)
}

func (s *Server) handleGetRequirement(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	_ = s.requirements.SyncExecution(r.Context(), session.User.TenantID, r.PathValue("id"))
	item, err := s.requirements.Detail(r.Context(), session.User.TenantID, r.PathValue("id"))
	if errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "需求不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	payload := map[string]any{"requirement": item.Requirement, "thread": item.Thread, "tasks": item.Tasks, "execution": item.Execution, "agent_turn": item.AgentTurn}
	if s.teamMemory != nil {
		if pack, packErr := s.teamMemory.LatestPack(r.Context(), session.User.TenantID, item.Requirement.ID); packErr == nil {
			payload["memory_pack"] = pack
		}
		if candidates, listErr := s.teamMemory.List(r.Context(), session.User.TenantID, item.Requirement.TeamID, []teammemory.State{teammemory.StateCandidate}, item.Requirement.ID, 20); listErr == nil {
			payload["memory_candidates"] = candidates
		}
	}
	writeJSON(w, 200, payload)
}

func (s *Server) handleRequirementMessage(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req struct {
		Type           string          `json:"type"`
		Content        string          `json:"content"`
		ReplyToID      string          `json:"reply_to_id"`
		IdempotencyKey string          `json:"idempotency_key"`
		Payload        json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
		writeError(w, 400, "消息内容无效")
		return
	}
	item, err := s.requirements.AppendMessage(r.Context(), session.User.TenantID, r.PathValue("id"), requirement.Message{Type: req.Type, SenderType: "human", SenderID: session.User.ID, SenderName: session.User.Name, Content: req.Content, ReplyToID: req.ReplyToID, IdempotencyKey: req.IdempotencyKey, Payload: req.Payload})
	if errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "需求群不存在")
		return
	}
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	response := map[string]any{"message": item}
	if (req.Type == "" || req.Type == "discussion.message") && s.control != nil {
		detail, detailErr := s.requirements.DetailForThread(r.Context(), session.User.TenantID, r.PathValue("id"))
		if detailErr != nil {
			writeError(w, 422, detailErr.Error())
			return
		}
		turn, turnErr := s.requirements.EnqueueAgentTurn(r.Context(), session.User.TenantID, detail.Requirement.ID, r.PathValue("id"), item.ID)
		if turnErr != nil {
			writeError(w, 422, turnErr.Error())
			return
		}
		response["agent_turn"] = turn
	}
	writeJSON(w, 201, response)
}

func (s *Server) handleRetryRequirementClarification(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	turn, err := s.requirements.RetryAgentTurn(r.Context(), session.User.TenantID, r.PathValue("id"))
	if errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "没有可重试的 Agent 回复")
		return
	}
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"agent_turn": turn})
}

func (s *Server) handleProposeRequirementTeam(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if _, err := s.requirements.Detail(r.Context(), session.User.TenantID, r.PathValue("id")); errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "需求不存在")
		return
	} else if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	if s.organization == nil {
		writeError(w, 503, "Agent 名录不可用")
		return
	}
	roles := []struct{ Tag, Role, Task, Description string }{
		{"orbit_pm_agent", "需求澄清", "完成需求定义与验收标准", "在群内完成范围、约束和验收标准确认。"},
		{"orbit_architect_agent", "技术方案", "设计技术方案", "形成架构、接口、数据模型和风险说明。"},
		{"orbit_dev_agent", "开发实现", "实现需求并提交代码", "使用隔离 Workspace 和 Codex 完成代码、测试与变更说明。"},
		{"orbit_test_agent", "测试验证", "验证需求与回归测试", "根据验收标准执行自动化与端到端测试并提交证据。"},
		{"orbit_reviewer_agent", "质量审查", "审查代码与交付证据", "检查正确性、安全、可维护性和需求一致性。"},
		{"orbit_release_agent", "发布观察", "发布并观察线上指标", "完成发布、健康检查、回滚准备和结果回写。"},
	}
	selected := []organization.AgentProfile{}
	seen := map[string]bool{}
	for _, role := range roles {
		agents, err := s.organization.FindAgents(session.User.TenantID, role.Tag)
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		if len(agents) == 0 {
			continue
		}
		agent := agents[0]
		if seen[agent.ID] {
			continue
		}
		if err := s.requirements.InviteAgent(r.Context(), session.User.TenantID, r.PathValue("id"), agent.ID, agent.Name, role.Role); err != nil {
			writeError(w, 422, err.Error())
			return
		}
		if err := s.requirements.PlanAgentTask(r.Context(), session.User.TenantID, r.PathValue("id"), agent.ID, agent.Name, role.Role, role.Task, role.Description); err != nil {
			writeError(w, 422, err.Error())
			return
		}
		selected = append(selected, agent)
		seen[agent.ID] = true
	}
	detail, _ := s.requirements.Detail(r.Context(), session.User.TenantID, r.PathValue("id"))
	writeJSON(w, 200, map[string]any{"agents": selected, "count": len(selected), "detail": detail})
}

func requirementTitle(objective string) string {
	v := strings.TrimSpace(objective)
	if v == "" {
		return "新需求"
	}
	if i := strings.IndexAny(v, "\n。！？"); i >= 0 {
		v = v[:i]
	}
	r := []rune(v)
	if len(r) > 60 {
		r = r[:60]
	}
	return string(r)
}
