package api

import (
	"strings"
	"testing"

	"orbit-runtime/internal/requirement"
)

func TestBuildRequirementDevelopmentContextKeepsLatestDiscussion(t *testing.T) {
	detail := &requirement.Detail{
		Requirement: requirement.Requirement{ID: "req_1", Title: "路由需求", Objective: "配置需求交给哪个 Agent 团队"},
		Thread: requirement.Thread{
			Summary:        "研发团队路由",
			ContextVersion: 7,
			Participants:   []requirement.Participant{{Type: "agent", ID: "agent_pm", DisplayName: "产品 Agent"}},
			Messages: []requirement.Message{
				{ID: "msg_created", SenderType: "human", SenderName: "用户", Content: "配置需求交给哪个团队"},
				{ID: "msg_noise", SenderType: "system", SenderName: "Orbit", Content: "开发 Agent 正在推进代码与测试"},
				{ID: "msg_acceptance", SenderType: "agent", SenderName: "需求 Agent", Content: "验收：支持路由规则、至少两个 Agent 团队、自动派发与审计。"},
			},
		},
		Tasks: []requirement.Task{{ID: "task_1", Title: "实现路由规则"}},
	}

	got := buildRequirementDevelopmentContext(detail)
	if got.ContextVersion != 7 || got.ThreadSummary != "研发团队路由" {
		t.Fatalf("unexpected thread metadata: %+v", got)
	}
	if len(got.Messages) != 2 {
		t.Fatalf("messages = %d, want 2 substantive messages", len(got.Messages))
	}
	if got.Messages[0].ID != "msg_created" || got.Messages[1].ID != "msg_acceptance" {
		t.Fatalf("messages are not chronological or latest context was lost: %+v", got.Messages)
	}
	if len(got.Participants) != 1 || len(got.Tasks) != 1 {
		t.Fatalf("participants/tasks missing: %+v", got)
	}
}

func TestBuildRequirementDevelopmentContextIsBoundedAndPrefersNewest(t *testing.T) {
	messages := make([]requirement.Message, maxRequirementContextMessages+3)
	for i := range messages {
		messages[i] = requirement.Message{ID: "old", SenderType: "human", Content: strings.Repeat("旧", 2000)}
	}
	messages[len(messages)-1] = requirement.Message{ID: "latest", SenderType: "agent", Content: strings.Repeat("验", maxRequirementMessageRunes+100)}

	got := buildRequirementDevelopmentContext(&requirement.Detail{Thread: requirement.Thread{Messages: messages}})
	if len(got.Messages) > maxRequirementContextMessages {
		t.Fatalf("messages = %d, want at most %d", len(got.Messages), maxRequirementContextMessages)
	}
	if got.Messages[len(got.Messages)-1].ID != "latest" {
		t.Fatalf("latest message was not retained: %+v", got.Messages)
	}
	total := 0
	for _, message := range got.Messages {
		total += len([]rune(message.Content))
	}
	if total > maxRequirementContextRunes {
		t.Fatalf("context runes = %d, want at most %d", total, maxRequirementContextRunes)
	}
	if len([]rune(got.Messages[len(got.Messages)-1].Content)) != maxRequirementMessageRunes {
		t.Fatalf("latest message was not capped per message")
	}
}

func TestTruncateRunesPreservesUnicode(t *testing.T) {
	if got := truncateRunes("需求验收", 3); got != "需求…" {
		t.Fatalf("truncateRunes = %q", got)
	}
}
