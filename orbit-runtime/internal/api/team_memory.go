package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/teammemory"
	"orbit-runtime/internal/work"
)

func (s *Server) handleListTeamMemory(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	states := []teammemory.State{}
	for _, value := range strings.Split(r.URL.Query().Get("state"), ",") {
		if value = strings.TrimSpace(value); value != "" {
			states = append(states, teammemory.State(value))
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	assets, err := s.teamMemory.List(r.Context(), session.User.TenantID, r.URL.Query().Get("team_id"), states, r.URL.Query().Get("requirement_id"), limit)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"assets": assets, "count": len(assets)})
}

func (s *Server) handleReviewTeamMemory(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var req teammemory.ReviewRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	asset, err := s.teamMemory.Review(r.Context(), session.User.TenantID, r.PathValue("id"), session.User.ID, req)
	if errors.Is(err, teammemory.ErrNotFound) {
		writeError(w, 404, "记忆资产不存在或已完成审核")
		return
	}
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, 200, asset)
}

func (s *Server) handlePreviewRequirementMemoryPack(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	detail, err := s.requirements.Detail(r.Context(), session.User.TenantID, r.PathValue("id"))
	if errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "需求不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	pack, err := s.teamMemory.Assemble(r.Context(), session.User.TenantID, detail.Requirement.TeamID, detail.Requirement.ID, detail.Requirement.Objective, "orbit", "", detail.Thread.ContextVersion)
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, pack)
}

func (s *Server) handleCaptureRequirementMemory(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	detail, err := s.requirements.Detail(r.Context(), session.User.TenantID, r.PathValue("id"))
	if errors.Is(err, requirement.ErrNotFound) {
		writeError(w, 404, "需求不存在")
		return
	}
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	var run *work.Run
	if detail.Execution != nil {
		run, _ = s.works.Run(session.User.TenantID, detail.Execution.RunID)
	}
	assets, err := s.captureRequirementCandidates(r.Context(), session.User.TenantID, detail, run, nil, session.User.ID)
	if err != nil {
		writeError(w, 422, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"assets": assets, "count": len(assets)})
}

func (s *Server) captureRequirementCandidates(ctx context.Context, tenant string, detail *requirement.Detail, run *work.Run, approval *work.Approval, actor string) ([]*teammemory.Asset, error) {
	if detail == nil {
		return nil, errors.New("requirement detail is required")
	}
	recent := make([]string, 0, 8)
	for i := len(detail.Thread.Messages) - 1; i >= 0 && len(recent) < 8; i-- {
		message := detail.Thread.Messages[i]
		if message.SenderType == "human" || message.SenderType == "agent" {
			recent = append(recent, message.SenderName+": "+truncateRunes(strings.TrimSpace(message.Content), 1200))
		}
	}
	for left, right := 0, len(recent)-1; left < right; left, right = left+1, right-1 {
		recent[left], recent[right] = recent[right], recent[left]
	}
	runID, approvalState, approvalNote := "", "", ""
	artifacts, steps := []map[string]any{}, []map[string]any{}
	if run != nil {
		runID = run.ID
		for _, item := range run.Artifacts {
			artifacts = append(artifacts, map[string]any{"id": item.ID, "name": item.Name, "media_type": item.MediaType, "sha256": item.SHA256})
		}
		for _, step := range run.Steps {
			steps = append(steps, map[string]any{"id": step.ID, "name": step.Name, "kind": step.Kind, "state": step.State})
		}
	}
	if approval != nil {
		approvalState, approvalNote = approval.State, approval.DecisionNote
	}
	evidence, _ := json.Marshal(map[string]any{"requirement_id": detail.Requirement.ID, "run_id": runID, "context_version": detail.Thread.ContextVersion, "approval_state": approvalState, "approval_note": approvalNote, "artifacts": artifacts, "steps": steps})
	base := teammemory.CreateCandidateRequest{TeamID: detail.Requirement.TeamID, Confidence: teammemory.ConfidenceWeak, Repository: "orbit", SourceRequirementID: detail.Requirement.ID, SourceRunID: runID, Evidence: evidence, CreatedBy: actor, Tags: []string{"requirement", detail.Requirement.Priority}}
	chatReq := base
	chatReq.Type = teammemory.AssetChat
	chatReq.Title = "需求现场 · " + detail.Requirement.Title
	chatReq.Summary = "需求目标、最近确认内容和任务现场，供后续相似需求恢复背景。"
	chatReq.Content = strings.TrimSpace("目标：" + detail.Requirement.Objective + "\n讨论摘要：" + detail.Thread.Summary + "\n最近确认：\n" + strings.Join(recent, "\n"))
	chat, err := s.teamMemory.CreateCandidate(ctx, tenant, chatReq)
	if err != nil {
		return nil, err
	}
	assets := []*teammemory.Asset{chat}
	if run != nil {
		verified := base
		verified.Type = teammemory.AssetWiki
		verified.Title = "交付证据 · " + detail.Requirement.Title
		verified.Summary = "代码、测试与人工审核形成的交付证据；发布前仍需团队确认适用范围。"
		verified.Content = strings.TrimSpace("需求：" + detail.Requirement.Objective + "\n运行：" + run.ID + "\n状态：" + string(run.State) + "\n审核：" + approvalState + " " + approvalNote + "\n该资产的事实以关联的 Step、Artifact、Git 变更和测试证据为准。")
		wiki, createErr := s.teamMemory.CreateCandidate(ctx, tenant, verified)
		if createErr != nil {
			return nil, createErr
		}
		assets = append(assets, wiki)
	}
	return assets, nil
}

func requirementIDFromRun(run *work.Run) string {
	if run == nil || len(run.Input) == 0 {
		return ""
	}
	var input struct {
		RequirementID string `json:"requirement_id"`
	}
	_ = json.Unmarshal(run.Input, &input)
	return input.RequirementID
}
