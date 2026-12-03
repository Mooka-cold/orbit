// Package business exposes Orbit's user-facing task projection. It deliberately
// hides runtime vocabulary until a caller requests technical evidence.
package business

import (
	"encoding/json"
	"time"
)

type Task struct {
	ID                 string          `json:"id"`
	TenantID           string          `json:"tenant_id"`
	TeamID             string          `json:"team_id"`
	TeamName           string          `json:"team_name"`
	Title              string          `json:"title"`
	Objective          string          `json:"objective"`
	RequesterUserID    string          `json:"requester_user_id"`
	OwnerUserID        string          `json:"owner_user_id,omitempty"`
	OwnerAgentID       string          `json:"owner_agent_id,omitempty"`
	WorkID             string          `json:"work_id,omitempty"`
	CurrentRunID       string          `json:"current_run_id,omitempty"`
	Status             string          `json:"status"`
	Health             string          `json:"health"`
	Priority           string          `json:"priority"`
	CurrentStage       string          `json:"current_stage,omitempty"`
	AttentionReason    string          `json:"attention_reason,omitempty"`
	DeadlineAt         *time.Time      `json:"deadline_at,omitempty"`
	SLAMinutes         int             `json:"sla_minutes"`
	CompletionCriteria json.RawMessage `json:"completion_criteria"`
	InputStatus        json.RawMessage `json:"input_status"`
	OutputStatus       json.RawMessage `json:"output_status"`
	BudgetUSD          float64         `json:"budget_usd"`
	CostUSD            float64         `json:"cost_usd"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
	FinishedAt         *time.Time      `json:"finished_at,omitempty"`
}

type Step struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Capability string     `json:"capability,omitempty"`
	State      string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type Artifact struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	MediaType string    `json:"media_type"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

type Event struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	From      string          `json:"from_status,omitempty"`
	To        string          `json:"to_status,omitempty"`
	ActorType string          `json:"actor_type"`
	ActorID   string          `json:"actor_id,omitempty"`
	Summary   string          `json:"summary"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt time.Time       `json:"created_at"`
}

type Detail struct {
	Task       Task       `json:"task"`
	Steps      []Step     `json:"steps"`
	Artifacts  []Artifact `json:"artifacts"`
	Events     []Event    `json:"events"`
	ApprovalID string     `json:"approval_id,omitempty"`
	Approval   string     `json:"approval_state,omitempty"`
	Error      string     `json:"run_error,omitempty"`
}

type InboxItem struct {
	ID          string     `json:"id"`
	TaskID      string     `json:"task_id"`
	TaskTitle   string     `json:"task_title"`
	Type        string     `json:"type"`
	Title       string     `json:"title"`
	Detail      string     `json:"detail"`
	Impact      string     `json:"impact"`
	ActionLabel string     `json:"action_label"`
	State       string     `json:"state"`
	Priority    string     `json:"priority"`
	DueAt       *time.Time `json:"due_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type Home struct {
	RoleLabel string      `json:"role_label"`
	Metrics   HomeMetrics `json:"metrics"`
	Attention []InboxItem `json:"attention"`
	Recent    []Task      `json:"recent_tasks"`
}

type HomeMetrics struct {
	Total             int     `json:"total"`
	Completed         int     `json:"completed"`
	Running           int     `json:"running"`
	WaitingForMe      int     `json:"waiting_for_me"`
	AtRisk            int     `json:"at_risk"`
	Failed            int     `json:"failed"`
	OnTimeNumerator   int     `json:"on_time_numerator"`
	OnTimeDenominator int     `json:"on_time_denominator"`
	CostUSD           float64 `json:"cost_usd"`
}

type CreateTaskRequest struct {
	Title              string          `json:"title"`
	Objective          string          `json:"objective"`
	TeamID             string          `json:"team_id,omitempty"`
	Priority           string          `json:"priority,omitempty"`
	DeadlineAt         *time.Time      `json:"deadline_at,omitempty"`
	SLAMinutes         int             `json:"sla_minutes,omitempty"`
	CompletionCriteria json.RawMessage `json:"completion_criteria,omitempty"`
}

type ConfigureTaskRequest struct {
	Input              json.RawMessage `json:"input"`
	Output             json.RawMessage `json:"output"`
	CompletionCriteria json.RawMessage `json:"completion_criteria,omitempty"`
	Confirm            bool            `json:"confirm,omitempty"`
	MissingPlugins     []string        `json:"-"`
}

type ConfigurationResult struct {
	Task            *Task    `json:"task"`
	RequiredPlugins []string `json:"required_plugins"`
	MissingPlugins  []string `json:"missing_plugins"`
	Ready           bool     `json:"ready"`
}

type PluginInstallRequest struct {
	ID           string          `json:"id"`
	TaskID       string          `json:"task_id"`
	PluginName   string          `json:"plugin_name"`
	Status       string          `json:"status"`
	Reason       string          `json:"reason"`
	Requirements json.RawMessage `json:"requirements"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}
