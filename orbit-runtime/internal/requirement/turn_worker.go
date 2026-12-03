package requirement

import (
	"context"
	"log/slog"
	"time"

	"orbit-runtime/internal/enterprise"
)

// TurnWorker durably consumes requirement clarification turns. PostgreSQL is
// the queue and source of truth, so a process restart only delays a turn; it
// does not lose the user's message or execute the same lease twice.
type TurnWorker struct {
	store    *Store
	control  *enterprise.Controller
	log      *slog.Logger
	workerID string
}

func NewTurnWorker(store *Store, control *enterprise.Controller, log *slog.Logger) *TurnWorker {
	return &TurnWorker{store: store, control: control, log: log, workerID: newID("requirement-worker")}
}

func (w *TurnWorker) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			w.consume(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (w *TurnWorker) consume(ctx context.Context) {
	for {
		turn, err := w.store.ClaimAgentTurn(ctx, w.workerID, 5*time.Minute)
		if err != nil {
			w.log.Warn("requirement-turn.claim", "error", err)
			return
		}
		if turn == nil {
			return
		}
		w.process(ctx, turn)
	}
}

func (w *TurnWorker) process(parent context.Context, turn *AgentTurn) {
	detail, userContent, err := w.store.AgentTurnInput(parent, turn)
	if err != nil {
		_ = w.store.FailAgentTurn(parent, turn, err)
		return
	}
	sessionID := detail.Requirement.RuntimeSessionID
	if sessionID == "" {
		session, createErr := w.control.CreateSession(turn.TenantID, enterprise.CreateSessionRequest{Title: "需求澄清 · " + detail.Requirement.Title, WorkspaceID: "workspace_default", AgentID: "orbit_requirement_agent"})
		if createErr != nil {
			_ = w.store.FailAgentTurn(parent, turn, createErr)
			return
		}
		sessionID = session.ID
		if err = w.store.BindRuntimeSession(parent, turn.TenantID, turn.RequirementID, sessionID); err != nil {
			_ = w.store.FailAgentTurn(parent, turn, err)
			return
		}
	}
	if err = w.store.BindAgentTurnSession(parent, turn, sessionID); err != nil {
		_ = w.store.FailAgentTurn(parent, turn, err)
		return
	}
	prompt := "你是 Orbit 企业研发组织中的需求 Agent。你的职责是在需求群里通过自然、简洁的对话澄清需求，而不是一次给用户一张配置表。\n" +
		"当前需求：" + detail.Requirement.Title + "\n目标：" + detail.Requirement.Objective + "\n" +
		"用户刚刚回复：" + userContent + "\n\n请只输出一条适合直接发送到群里的中文消息。总结你刚确认的信息，然后只问 1-2 个最关键的下一步问题。信息足够时，明确说可以开始组建 Agent 团队，并列出可验证的验收标准。不要输出 JSON，不要解释你的系统身份。"
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()
	result, err := w.control.Prompt(ctx, turn.TenantID, sessionID, enterprise.PromptRequest{Content: prompt})
	if err != nil {
		w.log.Warn("requirement-turn.prompt", "turn_id", turn.ID, "error", err)
		_ = w.store.FailAgentTurn(context.WithoutCancel(parent), turn, err)
		return
	}
	if err = w.store.CompleteAgentTurn(context.WithoutCancel(parent), turn, result.Response); err != nil {
		w.log.Warn("requirement-turn.complete", "turn_id", turn.ID, "error", err)
	}
}
