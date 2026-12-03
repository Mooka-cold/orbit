// Package agenttask runs durable, multi-step tasks in short-lived sandboxes.
// Task state is persisted after every transition so a restarted server can
// continue at the first unfinished step.
package agenttask

import "time"

type State string

const (
	StatePlanning  State = "planning"
	StateQueued    State = "queued"
	StateRunning   State = "running"
	StatePaused    State = "paused"
	StateCompleted State = "completed"
	StateFailed    State = "failed"
)

type StepState string

const (
	StepPending   StepState = "pending"
	StepRunning   StepState = "running"
	StepCompleted StepState = "completed"
	StepFailed    StepState = "failed"
)

type Step struct {
	Index      int        `json:"index"`
	Command    string     `json:"command"`
	State      StepState  `json:"state"`
	Output     string     `json:"output,omitempty"`
	ExitCode   int        `json:"exit_code,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type Task struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Prompt    string    `json:"prompt"`
	PlannedBy string    `json:"planned_by"`
	State     State     `json:"state"`
	Steps     []Step    `json:"steps"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Error     string    `json:"error,omitempty"`
}

type CreateRequest struct {
	TenantID  string   `json:"tenant_id,omitempty"`
	Prompt    string   `json:"prompt"`
	Steps     []string `json:"steps,omitempty"`
	plannedBy string
}
