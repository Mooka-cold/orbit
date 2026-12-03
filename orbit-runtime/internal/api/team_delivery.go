package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/runtimeadapter"
	"orbit-runtime/internal/work"
)

const deliverySchema = "orbit.delivery/v1"

var deliveryRoles = []struct {
	Role, Tag, Name, Task, Instructions string
	ReadOnly                            bool
}{
	{"implement", "orbit_dev_agent", "Orbit Dev Agent", "实现需求并提交代码", "先阅读 requirement_context 中完整讨论与 acceptance 验收快照，再在当前隔离 Git 工作树实现需求。变更需小而可审查，包含必要测试。不要推送、合并、部署或访问宿主凭据。只编辑本任务相关文件，最后说明变更与验证方法。", false},
	{"test", "orbit_test_agent", "Orbit 测试 Agent", "验证需求与回归测试", "你是独立测试岗位。阅读前序开发产物，按 acceptance 验证本岗位职责。原交付源码只读；在 Orbit 准备的临时源码副本执行测试与构建，使用分配的 TMPDIR 存缓存，不使用全局 /tmp。不得修源码以使测试通过。缺依赖或权限时报告 blocked。后续代码审查与人工验收不属于本阶段阻塞条件；未执行的检查不得声称通过。", true},
	{"review", "orbit_reviewer_agent", "Orbit 代码审查 Agent", "审查代码与交付证据", "你是独立代码审查岗位。实际运行 git diff 等命令审查变更、测试证据及 acceptance。不要修改任何源码，不得把自述当作已验证事实。检查正确性、回归、安全和遗漏项；发现阻断问题返回 failed，证据不足返回 blocked。", true},
}

const verdictInstructions = `
最后必须输出一个独立 JSON 代码块：{"orbit_delivery":{"verdict":"passed|failed|blocked","summary":"具体结论","acceptance":[{"criterion":"原始验收项","result":"passed|failed|blocked","evidence":"实际命令或文件位置"}]}}。
verdict 是本岗位结论，并非最终交付结论。逐项提供本岗位职责范围内的实际证据；后续岗位尚未执行不构成本岗位阻塞。最终跨岗位证据由 Orbit 汇总，人工决定接受或拒绝。不要为得到通过而虚构命令、隐藏失败或缩减范围。`

func normalizeAcceptance(values []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	if len(values) > 20 {
		return nil, errors.New("验收标准最多 20 项")
	}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if len([]rune(v)) > 2000 {
			return nil, errors.New("每项验收标准最多 2000 字")
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("请先确认至少一项可验证的验收标准")
	}
	return out, nil
}

func (s *Server) startTeamDelivery(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tenant := session.User.TenantID
	if s.runtimes == nil || s.works == nil || s.organization == nil {
		writeError(w, 503, "团队执行能力尚未配置")
		return
	}
	var input struct {
		Acceptance []string `json:"acceptance"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, 400, "验收标准格式无效")
		return
	}
	detail, err := s.requirements.Detail(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "需求不存在")
		return
	}
	if detail.Execution != nil && detail.Execution.State != "cancelled" {
		writeError(w, 409, "已有本轮交付；失败时请从原步骤恢复，完成后查看证据与验收结果")
		return
	}
	if len(input.Acceptance) == 0 {
		var brief struct {
			Acceptance []string `json:"acceptance"`
		}
		_ = json.Unmarshal(detail.Requirement.Brief, &brief)
		input.Acceptance = brief.Acceptance
	}
	acceptance, err := normalizeAcceptance(input.Acceptance)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	_, _, err = s.runtimes.Route(r.Context(), runtimeadapter.RouteRequest{TenantID: tenant, WorkspaceID: "orbit", Preferred: runtimeadapter.EngineCodex, RequiredCoding: true})
	if err != nil {
		writeError(w, 503, "本机 Codex Runner 尚未就绪，请启动 make run-codex 后重试")
		return
	}
	agents := make([]organization.AgentProfile, 0, 3)
	seen := map[string]bool{}
	for _, role := range deliveryRoles {
		matches, findErr := s.organization.FindAgents(tenant, role.Tag)
		if findErr != nil {
			writeError(w, 500, findErr.Error())
			return
		}
		var chosen organization.AgentProfile
		for _, a := range matches {
			if a.Engine == runtimeadapter.EngineCodex && a.Status == "active" && !seen[a.ID] && hasAgentTag(a, role.Tag) {
				chosen = a
				break
			}
		}
		if chosen.ID == "" {
			created, createErr := s.organization.CreateAgent(tenant, organization.AgentProfile{Name: role.Name, Engine: runtimeadapter.EngineCodex, Tags: []string{role.Tag, "software_engineering"}, Model: "local Codex", Status: "active"})
			if createErr != nil {
				writeError(w, 422, createErr.Error())
				return
			}
			chosen = *created
		}
		if err := s.requirements.InviteAgent(r.Context(), tenant, detail.Requirement.ID, chosen.ID, chosen.Name, role.Task); err != nil {
			writeError(w, 500, err.Error())
			return
		}
		if err := s.requirements.PlanAgentTask(r.Context(), tenant, detail.Requirement.ID, chosen.ID, chosen.Name, role.Task, role.Task, role.Instructions); err != nil {
			writeError(w, 500, err.Error())
			return
		}
		seen[chosen.ID] = true
		agents = append(agents, chosen)
	}
	if err := s.requirements.ConfirmAcceptance(r.Context(), tenant, detail.Requirement.ID, session.User.ID, session.User.Name, acceptance); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	detail, err = s.requirements.Detail(r.Context(), tenant, detail.Requirement.ID)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	developmentContext := buildRequirementDevelopmentContext(detail)
	if s.teamMemory != nil {
		pack, packErr := s.teamMemory.Assemble(r.Context(), tenant, detail.Requirement.TeamID, detail.Requirement.ID, detail.Requirement.Objective, "orbit", "", detail.Thread.ContextVersion)
		if packErr != nil {
			writeError(w, 500, packErr.Error())
			return
		}
		developmentContext.MemoryPack = pack
	}
	steps := make([]work.StepDefinition, 0, 4)
	for i, role := range deliveryRoles {
		config := map[string]any{"engine": runtimeadapter.EngineCodex}
		if role.Role != "implement" {
			config["evidence_gate"] = true
		}
		steps = append(steps, work.StepDefinition{ID: "delivery_" + role.Role, Name: role.Task, Kind: work.StepAgent, AgentID: agents[i].ID, Role: role.Role, ReadOnly: role.ReadOnly, Instructions: role.Instructions + verdictInstructions, Config: config})
	}
	steps = append(steps, work.StepDefinition{ID: "delivery_accept", Name: "人工验收开发交付", Kind: work.StepApproval, Role: "approval", Instructions: "核对验收标准、Git 补丁、测试与独立审查证据。接受仅代表开发验收，代码尚未合并或上线。"})
	draft, err := s.works.CreateDraft(tenant, work.CreateDraftRequest{Prompt: detail.Requirement.Objective, Name: "团队交付 · " + shortText(detail.Requirement.Title, 28), OwnerAgentID: agents[0].ID})
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	outputs := []work.PortDefinition{{ID: "patch", Name: "代码补丁与执行证据", Kind: "artifact", Required: true, MediaTypes: []string{"text/x-diff", "application/json", "text/markdown"}}}
	if _, err = s.works.Update(tenant, draft.ID, work.UpdateRequest{Steps: &steps, OutputPorts: &outputs}); err != nil {
		writeError(w, 422, err.Error())
		return
	}
	if _, err = s.works.Publish(tenant, draft.ID); err != nil {
		writeError(w, 422, err.Error())
		return
	}
	raw, _ := json.Marshal(map[string]any{"delivery_schema": deliverySchema, "requirement_id": detail.Requirement.ID, "objective": detail.Requirement.Objective, "repository": "orbit", "thread_id": detail.Thread.ID, "requirement_context": developmentContext, "acceptance": acceptance})
	run, err := s.works.CreateRun(tenant, draft.ID, work.StartRunRequest{Input: raw, TriggerType: "manual", IdempotencyKey: "team-delivery:" + detail.Requirement.ID, DeferStart: true})
	if err != nil {
		writeError(w, 409, "无法启动交付，请检查是否已有运行："+err.Error())
		return
	}
	// The worker must not see a queued Run before its context and audit snapshot
	// are durable. Setup failures remain failed with evidence rather than running.
	failSetup := func(cause error) {
		_, _ = s.works.UpdateRun(tenant, run.ID, func(cur *work.Run) error {
			if cur.State != work.RunPlanning {
				return nil
			}
			cur.State = work.RunFailed
			cur.Error = "交付准备失败：" + cause.Error()
			return nil
		})
		writeError(w, 500, cause.Error())
	}
	if err = s.requirements.AttachRun(r.Context(), tenant, detail.Requirement.ID, run.ID); err != nil {
		failSetup(err)
		return
	}
	if developmentContext.MemoryPack != nil {
		if err = s.teamMemory.SavePack(r.Context(), developmentContext.MemoryPack, run.ID); err != nil {
			failSetup(err)
			return
		}
	}
	run, err = s.works.UpdateRun(tenant, run.ID, func(cur *work.Run) error {
		if cur.State != work.RunPlanning {
			return errors.New("交付准备期间状态已变化，请刷新查看")
		}
		var input map[string]any
		if err := json.Unmarshal(cur.Input, &input); err != nil {
			return err
		}
		input["delivery_prepared"] = true
		cur.Input, _ = json.Marshal(input)
		cur.State = work.RunQueued
		return nil
	})
	if err != nil {
		failSetup(err)
		return
	}
	if s.inlineWorkExecution {
		go s.workManager.Execute(context.Background(), tenant, run.ID)
	}
	writeJSON(w, 201, map[string]any{"work_id": draft.ID, "run": run, "agents": agents, "acceptance": acceptance})
}

func (s *Server) handleRequirementDelivery(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireTenant(w, r)
	if !ok {
		return
	}
	detail, err := s.requirements.Detail(r.Context(), tenant, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "需求不存在")
		return
	}
	response := map[string]any{"run": nil, "approval": nil, "acceptance": []string{}, "stages": []any{}, "artifacts": []work.Artifact{}, "checkpoints": []work.RunCheckpoint{}, "ready": false, "recovery": map[string]any{"can_retry": false, "reason": "确认验收标准后即可开始团队交付。", "completed_steps": 0}}
	if detail.Execution == nil {
		var brief struct {
			Acceptance []string `json:"acceptance"`
		}
		_ = json.Unmarshal(detail.Requirement.Brief, &brief)
		if brief.Acceptance != nil {
			response["acceptance"] = brief.Acceptance
		}
		writeJSON(w, 200, response)
		return
	}
	run, err := s.works.Run(tenant, detail.Execution.RunID)
	if err != nil {
		writeError(w, 500, "交付执行记录暂不可用")
		return
	}
	names := map[string]string{}
	if s.organization != nil {
		if snapshot, e := s.organization.Snapshot(tenant); e == nil {
			for _, a := range snapshot.Agents {
				names[a.ID] = a.Name
			}
		}
	}
	if err = s.requirements.SyncDelivery(r.Context(), tenant, detail.Requirement.ID, run, names); err != nil {
		s.log.Warn("delivery.projection", "error", err)
	}
	_ = s.requirements.SyncExecution(r.Context(), tenant, detail.Requirement.ID)
	var input struct {
		Acceptance []string `json:"acceptance"`
	}
	_ = json.Unmarshal(run.Input, &input)
	if input.Acceptance != nil {
		response["acceptance"] = input.Acceptance
	}
	response["run"] = run
	if run.Artifacts != nil {
		response["artifacts"] = run.Artifacts
	}
	if run.ApprovalID != "" {
		if approval, e := s.works.Approval(tenant, run.ApprovalID); e == nil {
			response["approval"] = approval
		}
	}
	if recorder, ok := s.works.(work.ExecutionRecorder); ok {
		cp, e := recorder.ListCheckpoints(tenant, run.ID)
		if e != nil {
			writeError(w, 500, "恢复记录读取失败")
			return
		}
		if cp != nil {
			response["checkpoints"] = cp
		}
	}
	stages := []map[string]any{}
	completed := 0
	next := ""
	for _, step := range run.Steps {
		if step.State == "completed" {
			completed++
		} else if next == "" {
			next = step.Name
		}
		if step.Kind != work.StepAgent {
			continue
		}
		stages = append(stages, map[string]any{"id": step.ID, "name": step.Name, "role": step.Role, "agent_id": step.AgentID, "agent_name": names[step.AgentID], "state": step.State, "attempt": step.Attempt, "engine": step.Engine, "session_id": step.SessionID, "error": step.Error, "output": step.Output, "started_at": step.StartedAt, "finished_at": step.FinishedAt})
	}
	response["stages"] = stages
	response["ready"] = deliveryReady(run)
	reason := "工作区、会话、步骤与产物已保存；服务重启后可继续。"
	var setup struct {
		Prepared bool `json:"delivery_prepared"`
	}
	_ = json.Unmarshal(run.Input, &setup)
	canRetry := run.State == work.RunFailed && setup.Prepared
	if canRetry {
		reason = "仅重新执行失败步骤，保留已完成岗位、原会话和历史证据；不会重新创建工作区。"
	}
	if run.State == work.RunFailed && !setup.Prepared {
		reason = "交付准备未完成，请检查上下文与存储配置；本轮尚未开始执行，不能跳过准备恢复。"
	}
	if run.State == work.RunCancelled {
		reason = "本轮已停止，历史证据保留；拒绝的结果不会通过恢复绕过人工验收。"
	}
	if run.State == work.RunCompleted {
		reason = "开发交付已验收。Git 分支与产物保留，合并和上线需另行完成。"
	}
	response["recovery"] = map[string]any{"can_retry": canRetry, "reason": reason, "completed_steps": completed, "next_step": next}
	writeJSON(w, 200, response)
}

func deliveryReady(run *work.Run) bool {
	if run == nil || run.State != work.RunAwaitingApproval {
		return false
	}
	var in struct {
		Schema     string   `json:"delivery_schema"`
		Prepared   bool     `json:"delivery_prepared"`
		Acceptance []string `json:"acceptance"`
	}
	if json.Unmarshal(run.Input, &in) != nil || in.Schema != deliverySchema || !in.Prepared || len(in.Acceptance) == 0 {
		return false
	}
	seen := map[string]bool{}
	agents, sessions := map[string]bool{}, map[string]bool{}
	for _, step := range run.Steps {
		if step.Kind != work.StepAgent {
			continue
		}
		if step.State != "completed" {
			return false
		}
		if step.Role == "" || seen[step.Role] || step.AgentID == "" || agents[step.AgentID] || step.SessionID == "" || sessions[step.SessionID] {
			return false
		}
		agents[step.AgentID], sessions[step.SessionID] = true, true
		if step.Role == "test" || step.Role == "review" {
			if work.ValidateRevisionProof(run, step) != nil {
				return false
			}
			if work.ValidateDeliveryProof(run.Input, step.Output) != nil {
				return false
			}
		}
		seen[step.Role] = true
	}
	return seen["implement"] && seen["test"] && seen["review"]
}

func (s *Server) recordRuntimeStage(ctx context.Context, run *work.Run, input work.AgentExecutionRequest, name, kind, content string) {
	if s.requirements == nil || run == nil {
		return
	}
	id := requirementIDFromRun(run)
	if id == "" {
		return
	}
	detail, err := s.requirements.Detail(ctx, run.TenantID, id)
	if err != nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{"run_id": run.ID, "step_id": input.StepID, "role": input.Role, "attempt": input.Attempt})
	_, err = s.requirements.AppendMessage(ctx, run.TenantID, detail.Thread.ID, requirement.Message{Type: kind, SenderType: "agent", SenderID: input.AgentID, SenderName: name, Content: content, CorrelationID: run.ID, IdempotencyKey: fmt.Sprintf("native:%s:%s:%d:%s", run.ID, input.StepID, input.Attempt, kind), Payload: payload})
	if err != nil {
		s.log.Warn("delivery.message", "error", err)
	}
}
