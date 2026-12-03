// Package work owns Orbit's durable business-work model. A Work is a
// versioned definition; a Run is one immutable execution of a published
// version. All records are tenant-scoped at the storage boundary.
package work

import (
	"encoding/json"
	"time"
)

type Status string

const (
	StatusDraft     Status = "draft"
	StatusPublished Status = "published"
	StatusPaused    Status = "paused"
	StatusArchived  Status = "archived"
)

type RunState string

const (
	RunQueued           RunState = "queued"
	RunPlanning         RunState = "planning"
	RunRunning          RunState = "running"
	RunAwaitingApproval RunState = "awaiting_approval"
	RunCompleted        RunState = "completed"
	RunFailed           RunState = "failed"
	RunCancelled        RunState = "cancelled"
)

type StepKind string

const (
	StepAgent    StepKind = "agent"
	StepSkill    StepKind = "skill"
	StepApproval StepKind = "approval"
	StepDelivery StepKind = "delivery"
)

type StepDefinition struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Kind         StepKind       `json:"kind"`
	AgentID      string         `json:"agent_id,omitempty"`
	Role         string         `json:"role,omitempty"`
	ReadOnly     bool           `json:"read_only,omitempty"`
	Skill        string         `json:"skill,omitempty"`
	Instructions string         `json:"instructions,omitempty"`
	Config       map[string]any `json:"config,omitempty"`
}

type PortDefinition struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"` // resource | dataset | parameter | artifact
	Required   bool            `json:"required"`
	MediaTypes []string        `json:"media_types,omitempty"`
	Schema     json.RawMessage `json:"schema,omitempty"`
	Plugin     string          `json:"plugin,omitempty"`
}

type InputBinding struct {
	PortID      string          `json:"port_id"`
	ResourceRef string          `json:"resource_ref,omitempty"`
	Value       json.RawMessage `json:"value,omitempty"`
	Version     int             `json:"version,omitempty"`
}

type OutputBinding struct {
	PortID string `json:"port_id"`
	Plugin string `json:"plugin"`
	Target string `json:"target,omitempty"`
}

type Trigger struct {
	ID             string          `json:"id"`
	Type           string          `json:"type"` // manual | cron | webhook
	Cron           string          `json:"cron,omitempty"`
	SecretHash     string          `json:"secret_hash,omitempty"`
	SecretHint     string          `json:"secret_hint,omitempty"`
	Enabled        bool            `json:"enabled"`
	Input          json.RawMessage `json:"input,omitempty"`
	InputBindings  []InputBinding  `json:"input_bindings,omitempty"`
	OutputBindings []OutputBinding `json:"output_bindings,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

type Work struct {
	ID                string           `json:"id"`
	TenantID          string           `json:"tenant_id"`
	Name              string           `json:"name"`
	Objective         string           `json:"objective"`
	Prompt            string           `json:"prompt"`
	OwnerAgentID      string           `json:"owner_agent_id"`
	PlanningSessionID string           `json:"planning_session_id,omitempty"`
	ApprovalUserID    string           `json:"approval_user_id,omitempty"`
	Status            Status           `json:"status"`
	CurrentVersion    int              `json:"current_version"`
	BudgetUSD         float64          `json:"budget_usd"`
	DeadlineMinutes   int              `json:"deadline_minutes"`
	Steps             []StepDefinition `json:"steps"`
	InputPorts        []PortDefinition `json:"input_ports"`
	OutputPorts       []PortDefinition `json:"output_ports"`
	Triggers          []Trigger        `json:"triggers"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

type Version struct {
	TenantID        string           `json:"tenant_id"`
	WorkID          string           `json:"work_id"`
	Version         int              `json:"version"`
	Name            string           `json:"name"`
	Objective       string           `json:"objective"`
	OwnerAgentID    string           `json:"owner_agent_id"`
	BudgetUSD       float64          `json:"budget_usd"`
	DeadlineMinutes int              `json:"deadline_minutes"`
	Steps           []StepDefinition `json:"steps"`
	InputPorts      []PortDefinition `json:"input_ports"`
	OutputPorts     []PortDefinition `json:"output_ports"`
	PublishedAt     time.Time        `json:"published_at"`
}

type StepRun struct {
	ID           string          `json:"id"`
	DefinitionID string          `json:"definition_id"`
	Name         string          `json:"name"`
	Kind         StepKind        `json:"kind"`
	AgentID      string          `json:"agent_id,omitempty"`
	Role         string          `json:"role,omitempty"`
	Engine       string          `json:"engine,omitempty"`
	SessionID    string          `json:"session_id,omitempty"`
	Attempt      int             `json:"attempt"`
	Skill        string          `json:"skill,omitempty"`
	State        string          `json:"state"`
	Input        json.RawMessage `json:"input,omitempty"`
	Output       json.RawMessage `json:"output,omitempty"`
	Error        string          `json:"error,omitempty"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
}

type Artifact struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	RunID     string    `json:"run_id"`
	Name      string    `json:"name"`
	MediaType string    `json:"media_type"`
	Path      string    `json:"path"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

type Approval struct {
	ID            string     `json:"id"`
	TenantID      string     `json:"tenant_id"`
	RunID         string     `json:"run_id"`
	StepRunID     string     `json:"step_run_id"`
	State         string     `json:"state"` // pending | approved | rejected
	RequestedFrom string     `json:"requested_from,omitempty"`
	Reason        string     `json:"reason"`
	DecisionNote  string     `json:"decision_note,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
}

type Run struct {
	ID                string          `json:"id"`
	TenantID          string          `json:"tenant_id"`
	WorkID            string          `json:"work_id"`
	WorkVersion       int             `json:"work_version"`
	OwnerAgentID      string          `json:"owner_agent_id"`
	DSHSessionID      string          `json:"dsh_session_id,omitempty"`
	RuntimeGeneration int             `json:"runtime_generation,omitempty"`
	State             RunState        `json:"state"`
	TriggerType       string          `json:"trigger_type"`
	IdempotencyKey    string          `json:"idempotency_key,omitempty"`
	Input             json.RawMessage `json:"input"`
	InputBindings     []InputBinding  `json:"input_bindings,omitempty"`
	OutputBindings    []OutputBinding `json:"output_bindings,omitempty"`
	Steps             []StepRun       `json:"steps"`
	Artifacts         []Artifact      `json:"artifacts"`
	ApprovalID        string          `json:"approval_id,omitempty"`
	Error             string          `json:"error,omitempty"`
	CostUSD           float64         `json:"cost_usd"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
	FinishedAt        *time.Time      `json:"finished_at,omitempty"`
}

type AgentExecutionRequest struct {
	TenantID     string          `json:"tenant_id"`
	RunID        string          `json:"run_id"`
	StepID       string          `json:"step_id,omitempty"`
	Attempt      int             `json:"attempt,omitempty"`
	Role         string          `json:"role,omitempty"`
	ReadOnly     bool            `json:"read_only,omitempty"`
	SessionID    string          `json:"session_id,omitempty"`
	Engine       string          `json:"engine,omitempty"`
	WorkspaceID  string          `json:"workspace_id"`
	AgentID      string          `json:"agent_id"`
	Objective    string          `json:"objective"`
	Instructions string          `json:"instructions"`
	Context      json.RawMessage `json:"context"`
}

type AgentExecutionResult struct {
	Engine            string          `json:"engine,omitempty"`
	SessionID         string          `json:"session_id"`
	Response          string          `json:"response"`
	RuntimeGeneration int             `json:"runtime_generation"`
	Patch             string          `json:"patch,omitempty"`
	ChangedFiles      []string        `json:"changed_files,omitempty"`
	Trace             json.RawMessage `json:"trace,omitempty"`
	Evidence          json.RawMessage `json:"evidence,omitempty"`
	RouteDecision     json.RawMessage `json:"route_decision,omitempty"`
}

type CreateDraftRequest struct {
	Prompt       string `json:"prompt"`
	Name         string `json:"name,omitempty"`
	OwnerAgentID string `json:"owner_agent_id,omitempty"`
}

type UpdateRequest struct {
	Name              *string           `json:"name,omitempty"`
	Objective         *string           `json:"objective,omitempty"`
	OwnerAgentID      *string           `json:"owner_agent_id,omitempty"`
	PlanningSessionID *string           `json:"planning_session_id,omitempty"`
	ApprovalUserID    *string           `json:"approval_user_id,omitempty"`
	BudgetUSD         *float64          `json:"budget_usd,omitempty"`
	DeadlineMinutes   *int              `json:"deadline_minutes,omitempty"`
	Steps             *[]StepDefinition `json:"steps,omitempty"`
	InputPorts        *[]PortDefinition `json:"input_ports,omitempty"`
	OutputPorts       *[]PortDefinition `json:"output_ports,omitempty"`
	Triggers          *[]Trigger        `json:"triggers,omitempty"`
}

type StartRunRequest struct {
	DeferStart     bool            `json:"-"`
	Input          json.RawMessage `json:"input"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
	TriggerType    string          `json:"trigger_type,omitempty"`
	InputBindings  []InputBinding  `json:"input_bindings,omitempty"`
	OutputBindings []OutputBinding `json:"output_bindings,omitempty"`
}

type StepCommit struct {
	ID             string          `json:"id"`
	TenantID       string          `json:"tenant_id"`
	RunID          string          `json:"run_id"`
	StepRunID      string          `json:"step_run_id"`
	Attempt        int             `json:"attempt"`
	InputHash      string          `json:"input_hash,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	ArtifactIDs    []string        `json:"artifact_ids"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
	FencingToken   int64           `json:"fencing_token"`
	CommittedAt    time.Time       `json:"committed_at"`
}

type RunCheckpoint struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	RunID        string          `json:"run_id"`
	StepRunID    string          `json:"step_run_id,omitempty"`
	Kind         string          `json:"kind"`
	Reason       string          `json:"reason"`
	Payload      json.RawMessage `json:"payload"`
	SafeToResume bool            `json:"safe_to_resume"`
	CreatedAt    time.Time       `json:"created_at"`
}

type SideEffectReceipt struct {
	ID             string          `json:"id"`
	TenantID       string          `json:"tenant_id"`
	RunID          string          `json:"run_id"`
	StepRunID      string          `json:"step_run_id"`
	Provider       string          `json:"provider"`
	IdempotencyKey string          `json:"idempotency_key"`
	RequestHash    string          `json:"request_hash"`
	State          string          `json:"state"`
	Receipt        json.RawMessage `json:"receipt"`
	CreatedAt      time.Time       `json:"created_at"`
}

type DecideRequest struct {
	Decision string `json:"decision"`
	Note     string `json:"note,omitempty"`
}

type CreateTriggerRequest struct {
	Type           string          `json:"type"`
	Cron           string          `json:"cron,omitempty"`
	Input          json.RawMessage `json:"input,omitempty"`
	InputBindings  []InputBinding  `json:"input_bindings,omitempty"`
	OutputBindings []OutputBinding `json:"output_bindings,omitempty"`
}

type CronFire struct {
	TenantID       string
	WorkID         string
	TriggerID      string
	Input          json.RawMessage
	InputBindings  []InputBinding
	OutputBindings []OutputBinding
	ScheduledAt    time.Time
}

type WebhookRoute struct {
	TenantID  string
	WorkID    string
	TriggerID string
	KeyHash   string
}
