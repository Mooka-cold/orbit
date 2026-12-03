// Package enterprise provides Orbit's tenant-scoped control-plane model.
// Every operation requires an explicit tenant identifier; DSH session ids are
// runtime details and are never used as an authorization boundary.
package enterprise

import (
	"encoding/json"
	"time"
)

type Tenant struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	IsolationMode string    `json:"isolation_mode"`
	CreatedAt     time.Time `json:"created_at"`
}

type SessionState string

const (
	SessionCreated     SessionState = "created"
	SessionStarting    SessionState = "starting"
	SessionRunning     SessionState = "running"
	SessionIdle        SessionState = "idle"
	SessionFailed      SessionState = "failed"
	SessionUnavailable SessionState = "runtime_unavailable"
)

type Session struct {
	ID                string         `json:"id"`
	TenantID          string         `json:"tenant_id"`
	WorkspaceID       string         `json:"workspace_id"`
	AgentID           string         `json:"agent_id"`
	Title             string         `json:"title"`
	Model             string         `json:"model"`
	State             SessionState   `json:"state"`
	RuntimeGeneration int            `json:"runtime_generation"`
	Events            []SessionEvent `json:"events"`
	LastResponse      string         `json:"last_response,omitempty"`
	Error             string         `json:"error,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

// SessionEvent is Orbit's immutable copy of one DSH runtime fact. RuntimeSeq
// preserves the DSH event order while Seq provides a contiguous Orbit order.
type SessionEvent struct {
	Seq        int64           `json:"seq"`
	RuntimeSeq int64           `json:"runtime_seq,omitempty"`
	Type       string          `json:"type"`
	Data       json.RawMessage `json:"data"`
	RecordedAt time.Time       `json:"recorded_at"`
}

type RuntimeState string

const (
	RuntimeUnconfigured RuntimeState = "unconfigured"
	RuntimeStopped      RuntimeState = "stopped"
	RuntimeStarting     RuntimeState = "starting"
	RuntimeReady        RuntimeState = "ready"
	RuntimeDegraded     RuntimeState = "degraded"
)

type RuntimeStatus struct {
	State       RuntimeState `json:"state"`
	TenantID    string       `json:"tenant_id"`
	WorkspaceID string       `json:"workspace_id"`
	Provider    string       `json:"provider"`
	Model       string       `json:"model"`
	PID         int          `json:"pid,omitempty"`
	Generation  int          `json:"generation"`
	StartedAt   *time.Time   `json:"started_at,omitempty"`
	LastError   string       `json:"last_error,omitempty"`
	PinnedDSH   string       `json:"pinned_dsh"`
}

type CreateTenantRequest struct {
	Name string `json:"name"`
}

type CreateSessionRequest struct {
	Title       string `json:"title"`
	WorkspaceID string `json:"workspace_id"`
	AgentID     string `json:"agent_id"`
	Model       string `json:"model,omitempty"`
}

type PromptRequest struct {
	Content string `json:"content"`
}

type PromptResult struct {
	SessionID string `json:"session_id"`
	Response  string `json:"response"`
	State     string `json:"state"`
}
