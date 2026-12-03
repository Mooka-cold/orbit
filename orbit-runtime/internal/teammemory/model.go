// Package teammemory owns tenant-scoped, team-owned memory assets.
//
// Unlike the private per-agent cache in package memory, these records are
// organization assets. They keep scope, evidence, review state and validity
// so an execution engine only receives memory that Orbit has authorized for
// the current task.
package teammemory

import (
	"encoding/json"
	"time"
)

type AssetType string

const (
	AssetChat      AssetType = "chat"
	AssetWiki      AssetType = "wiki"
	AssetCodeGraph AssetType = "code_graph"
	AssetSkill     AssetType = "skill"
)

type State string

const (
	StateCandidate  State = "candidate"
	StatePublished  State = "published"
	StateBackground State = "background"
	StateRejected   State = "rejected"
	StateExpired    State = "expired"
)

type Confidence string

const (
	ConfidenceStrong     Confidence = "strong"
	ConfidenceWeak       Confidence = "weak"
	ConfidenceBackground Confidence = "background"
)

type Asset struct {
	ID                  string          `json:"id"`
	TenantID            string          `json:"tenant_id"`
	TeamID              string          `json:"team_id"`
	Type                AssetType       `json:"type"`
	Title               string          `json:"title"`
	Summary             string          `json:"summary"`
	Content             string          `json:"content"`
	State               State           `json:"state"`
	Confidence          Confidence      `json:"confidence"`
	ProjectID           string          `json:"project_id,omitempty"`
	Repository          string          `json:"repository,omitempty"`
	Branch              string          `json:"branch,omitempty"`
	PathScopes          []string        `json:"path_scopes"`
	Tags                []string        `json:"tags"`
	SourceRequirementID string          `json:"source_requirement_id,omitempty"`
	SourceRunID         string          `json:"source_run_id,omitempty"`
	Evidence            json.RawMessage `json:"evidence"`
	Version             int             `json:"version"`
	ValidFrom           *time.Time      `json:"valid_from,omitempty"`
	ValidTo             *time.Time      `json:"valid_to,omitempty"`
	LastVerifiedAt      *time.Time      `json:"last_verified_at,omitempty"`
	CreatedBy           string          `json:"created_by"`
	ReviewedBy          string          `json:"reviewed_by,omitempty"`
	ReviewNote          string          `json:"review_note,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

type CreateCandidateRequest struct {
	TeamID              string
	Type                AssetType
	Title               string
	Summary             string
	Content             string
	Confidence          Confidence
	ProjectID           string
	Repository          string
	Branch              string
	PathScopes          []string
	Tags                []string
	SourceRequirementID string
	SourceRunID         string
	Evidence            json.RawMessage
	CreatedBy           string
}

type ReviewRequest struct {
	Decision string `json:"decision"` // publish | background | reject
	Note     string `json:"note"`
}

type PackAsset struct {
	ID              string     `json:"id"`
	Type            AssetType  `json:"type"`
	Title           string     `json:"title"`
	Summary         string     `json:"summary"`
	Content         string     `json:"content"`
	Confidence      Confidence `json:"confidence"`
	Repository      string     `json:"repository,omitempty"`
	Branch          string     `json:"branch,omitempty"`
	SourceRunID     string     `json:"source_run_id,omitempty"`
	Evidence        any        `json:"evidence,omitempty"`
	SelectionReason string     `json:"selection_reason"`
}

type ContextPack struct {
	ID             string      `json:"id"`
	TenantID       string      `json:"tenant_id"`
	TeamID         string      `json:"team_id"`
	RequirementID  string      `json:"requirement_id"`
	RunID          string      `json:"run_id,omitempty"`
	ContextVersion int64       `json:"context_version"`
	Objective      string      `json:"objective"`
	Assets         []PackAsset `json:"assets"`
	CreatedAt      time.Time   `json:"created_at"`
}
