package requirement

import (
	"encoding/json"
	"time"
)

type Requirement struct {
	ID               string          `json:"id"`
	TenantID         string          `json:"tenant_id"`
	TeamID           string          `json:"team_id"`
	Title            string          `json:"title"`
	Objective        string          `json:"objective"`
	Brief            json.RawMessage `json:"brief"`
	InitiatorType    string          `json:"initiator_type"`
	InitiatorID      string          `json:"initiator_id"`
	Status           string          `json:"status"`
	Health           string          `json:"health"`
	Priority         string          `json:"priority"`
	CurrentStage     string          `json:"current_stage"`
	AttentionReason  string          `json:"attention_reason,omitempty"`
	RuntimeSessionID string          `json:"runtime_session_id,omitempty"`
	DeadlineAt       *time.Time      `json:"deadline_at,omitempty"`
	BudgetUSD        float64         `json:"budget_usd"`
	CostUSD          float64         `json:"cost_usd"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	CompletedAt      *time.Time      `json:"completed_at,omitempty"`
}

type Thread struct {
	ID             string        `json:"id"`
	RequirementID  string        `json:"requirement_id"`
	Title          string        `json:"title"`
	Status         string        `json:"status"`
	Summary        string        `json:"summary"`
	ContextVersion int64         `json:"context_version"`
	Participants   []Participant `json:"participants"`
	Messages       []Message     `json:"messages"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

type Participant struct {
	Type        string    `json:"type"`
	ID          string    `json:"id"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	State       string    `json:"state"`
	JoinedAt    time.Time `json:"joined_at"`
}

type Message struct {
	ID             string          `json:"id"`
	ThreadID       string          `json:"thread_id"`
	Type           string          `json:"type"`
	SenderType     string          `json:"sender_type"`
	SenderID       string          `json:"sender_id"`
	SenderName     string          `json:"sender_name"`
	Content        string          `json:"content"`
	ReplyToID      string          `json:"reply_to_id,omitempty"`
	CorrelationID  string          `json:"correlation_id,omitempty"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
	Payload        json.RawMessage `json:"payload"`
	CreatedAt      time.Time       `json:"created_at"`
}

type Task struct {
	ID            string          `json:"id"`
	RequirementID string          `json:"requirement_id"`
	ParentTaskID  string          `json:"parent_task_id,omitempty"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	Type          string          `json:"type"`
	State         string          `json:"state"`
	AssigneeType  string          `json:"assignee_type,omitempty"`
	AssigneeID    string          `json:"assignee_id,omitempty"`
	DependencyIDs json.RawMessage `json:"dependency_ids"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
	CompletedAt   *time.Time      `json:"completed_at,omitempty"`
}

type Detail struct {
	Requirement Requirement `json:"requirement"`
	Thread      Thread      `json:"thread"`
	Tasks       []Task      `json:"tasks"`
	Execution   *Execution  `json:"execution,omitempty"`
	AgentTurn   *AgentTurn  `json:"agent_turn,omitempty"`
}

type AgentTurn struct {
	ID            string     `json:"id"`
	TenantID      string     `json:"tenant_id,omitempty"`
	RequirementID string     `json:"requirement_id"`
	ThreadID      string     `json:"thread_id"`
	UserMessageID string     `json:"user_message_id"`
	SessionID     string     `json:"session_id,omitempty"`
	State         string     `json:"state"`
	FencingToken  int64      `json:"fencing_token,omitempty"`
	Attempt       int        `json:"attempt"`
	Error         string     `json:"error,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

type Execution struct {
	RunID     string    `json:"run_id"`
	WorkID    string    `json:"work_id"`
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type CreateRequest struct {
	Title      string     `json:"title"`
	Objective  string     `json:"objective"`
	TeamID     string     `json:"team_id,omitempty"`
	Priority   string     `json:"priority,omitempty"`
	DeadlineAt *time.Time `json:"deadline_at,omitempty"`
	BudgetUSD  float64    `json:"budget_usd,omitempty"`
}
