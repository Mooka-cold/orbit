// Package service wraps the kernel with a stable, queryable surface.
// One Service = one in-memory state. For multi-tenant in Phase 1.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/intent"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/memory"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
)

type Service struct {
	log     *slog.Logger
	policy  policy.Engine
	gateway *skill.Gateway
	cp      checkpoint.Store
	writer  kernel.SpanWriter
	mem     *memory.Store
	mu      sync.RWMutex
}

func New(log *slog.Logger, pol policy.Engine, gw *skill.Gateway, cp checkpoint.Store, w kernel.SpanWriter, mem *memory.Store) *Service {
	return &Service{log: log, policy: pol, gateway: gw, cp: cp, writer: w, mem: mem}
}

func (s *Service) Kernel(autoApprove bool) *kernel.Kernel {
	return kernel.New(s.log, s.policy, s.gateway, s.cp, s.writer, autoApprove)
}

// Run executes one intent end-to-end and returns the full trace.
func (s *Service) Run(ctx context.Context, in *intent.Intent, autoApprove bool) (*span.Span, error) {
	k := s.Kernel(autoApprove)
	return k.Run(ctx, in)
}

// GetByRunID returns all spans for a run, sorted by StartedAt.
func (s *Service) GetByRunID(ctx context.Context, runID string) []*span.Span {
	return s.GetByRunIDForTenant(ctx, "", runID)
}

func (s *Service) GetByRunIDForTenant(ctx context.Context, tenantID, runID string) []*span.Span {
	mw, ok := s.writer.(*kernel.MemorySpanWriter)
	if !ok {
		return nil
	}
	all := mw.All(ctx, runID)
	if tenantID != "" {
		filtered := all[:0]
		for _, sp := range all {
			if spanTenant(sp) == tenantID {
				filtered = append(filtered, sp)
			}
		}
		all = filtered
	}
	sort.Slice(all, func(i, j int) bool { return all[i].StartedAt.Before(all[j].StartedAt) })
	return all
}

// RunSummary is the lightweight projection for list endpoints.
type RunSummary struct {
	RunID      string     `json:"run_id"`
	AgentID    string     `json:"agent_id"`
	Tool       string     `json:"tool"`
	IntentText string     `json:"intent_text"`
	State      span.State `json:"state"`
	LatencyMS  int        `json:"latency_ms"`
	CostUSD    float64    `json:"cost_usd"`
	StartedAt  string     `json:"started_at"`
	FinishedAt string     `json:"finished_at"`
	ErrorText  string     `json:"error_text,omitempty"`
}

// ListRuns returns the most recent N run summaries (one per RunID, last span = terminal).
func (s *Service) ListRuns(ctx context.Context, limit int) []RunSummary {
	return s.ListRunsForTenant(ctx, "", "", limit)
}

func (s *Service) ListRunsForTenant(ctx context.Context, tenantID, agentID string, limit int) []RunSummary {
	mw, ok := s.writer.(*kernel.MemorySpanWriter)
	if !ok {
		return nil
	}
	all := mw.All(ctx, "")
	byRun := map[string]*span.Span{}
	for _, sp := range all {
		if tenantID != "" && spanTenant(sp) != tenantID {
			continue
		}
		if agentID != "" && spanAgent(sp) != agentID {
			continue
		}
		cur, exists := byRun[sp.RunID]
		if !exists || sp.StartedAt.After(cur.StartedAt) {
			byRun[sp.RunID] = sp
		}
	}
	out := make([]RunSummary, 0, len(byRun))
	for _, sp := range byRun {
		out = append(out, summarize(sp))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt > out[j].StartedAt
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func summarize(sp *span.Span) RunSummary {
	lat := 0
	if sp.LatencyMS != nil {
		lat = *sp.LatencyMS
	}
	r := RunSummary{
		RunID:     sp.RunID,
		State:     sp.State,
		LatencyMS: lat,
		StartedAt: sp.StartedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if sp.FinishedAt != nil {
		r.FinishedAt = sp.FinishedAt.Format("2006-01-02T15:04:05Z07:00")
	}
	var in struct {
		Actor struct {
			AgentID string `json:"agent_id"`
		} `json:"actor"`
		Target struct {
			Tool string `json:"tool"`
		} `json:"target"`
		Explain *struct {
			Rationale string `json:"rationale"`
		} `json:"explain"`
	}
	if len(sp.Input) > 0 {
		_ = json.Unmarshal(sp.Input, &in)
	}
	r.AgentID = in.Actor.AgentID
	r.Tool = in.Target.Tool
	if in.Explain != nil {
		r.IntentText = in.Explain.Rationale
	}
	r.ErrorText = sp.Error
	return r
}

// AgentView is the per-agent projection. Identity is the canonical agent_id
// from the kernel; Name is a Phase 0 friendly alias seeded by the server.
// Memory and run counts are derived live, not stored.
//
// InFlight* fields describe the most recent non-terminal run (if any). They
// are the heartbeat source for the UI's "alive for Xs" indicator. They are
// zero/empty when no in-flight run exists.
type AgentView struct {
	AgentID        string               `json:"agent_id"`
	Name           string               `json:"name"`
	Description    string               `json:"description"`
	Status         string               `json:"status"`
	Runs           RunStats             `json:"runs"`
	LastActive     string               `json:"last_active,omitempty"`
	InFlightRunID  string               `json:"in_flight_run_id,omitempty"`
	InFlightState  span.State           `json:"in_flight_state,omitempty"`
	InFlightAgeSec int                  `json:"in_flight_age_sec,omitempty"`
	Memory         map[memory.State]int `json:"memory_by_state"`
	MemoryTotal    int                  `json:"memory_total"`
}

// RunStats is the truthful histogram of a single agent's runs.
// A run is counted by its TERMINAL span (or its latest non-terminal span
// if still in progress). "Run count = Done + Failed + AwaitingApproval +
// InProgress" — never a per-span tally, which would lie.
type RunStats struct {
	Total            int `json:"total"`
	Done             int `json:"done"`
	Failed           int `json:"failed"`
	AwaitingApproval int `json:"awaiting_approval"`
	InProgress       int `json:"in_progress"`
}

// agentMeta is the Phase 0 friendly-name table. Phase 1: read from Registry.
var agentMeta = map[string]struct {
	Name, Description, Status string
}{
	"agent_mori": {
		Name:        "Mori",
		Description: "Customer insights. Slow, deliberate, audit-friendly.",
		Status:      "active",
	},
	"agent_sage": {
		Name:        "Sage",
		Description: "Treasury and reconciliation. Numbers-first, conservative.",
		Status:      "active",
	},
}

// ListAgents returns every agent that has appeared in runs or has memory.
// Stable order: by AgentID ascending.
//
// Each agent's run histogram is computed by:
//  1. Grouping all spans by RunID.
//  2. Picking the most-recent span per RunID (by StartedAt).
//  3. Bucketing by that span's terminal state.
//
// This prevents the previous lie where every intermediate span was counted
// as a separate run.
func (s *Service) ListAgents(ctx context.Context) []AgentView {
	return s.ListAgentsForTenant(ctx, "")
}

func (s *Service) ListAgentsForTenant(ctx context.Context, tenantID string) []AgentView {
	seen := map[string]*AgentView{}

	// Step 1: walk spans, derive latest span per RunID, attribute to agent.
	type runTail struct {
		agentID string
		sp      *span.Span
	}
	tails := map[string]*runTail{} // runID -> tail
	for _, sp := range s.allSpans(ctx) {
		if tenantID != "" && spanTenant(sp) != tenantID {
			continue
		}
		var in struct {
			Actor struct {
				AgentID string `json:"agent_id"`
			} `json:"actor"`
		}
		if len(sp.Input) == 0 {
			continue
		}
		if err := json.Unmarshal(sp.Input, &in); err != nil || in.Actor.AgentID == "" {
			continue
		}
		cur, ok := tails[sp.RunID]
		if !ok || sp.StartedAt.After(cur.sp.StartedAt) {
			tails[sp.RunID] = &runTail{agentID: in.Actor.AgentID, sp: sp}
		}
	}

	// Step 2: bucket each run by terminal state. For in-flight runs, also
	// track the most-recent one per agent so the UI can render its age.
	latestInFlight := map[string]time.Time{} // agentID -> StartedAt of most recent in-flight run
	for runID, t := range tails {
		_ = runID
		v, ok := seen[t.agentID]
		if !ok {
			meta, hasMeta := agentMeta[t.agentID]
			v = &AgentView{
				AgentID:     t.agentID,
				Name:        t.agentID,
				Description: "",
				Status:      "active",
				Memory:      map[memory.State]int{},
			}
			if hasMeta {
				v.Name = meta.Name
				v.Description = meta.Description
				v.Status = meta.Status
			}
			seen[t.agentID] = v
		}
		v.Runs.Total++
		if t.sp.State.IsHalted() {
			// A halted run has settled into one of the three observable
			// end states. Bucket it accurately.
			switch t.sp.State {
			case span.StateDone:
				v.Runs.Done++
			case span.StateFailed:
				v.Runs.Failed++
			case span.StateAwaitingApproval:
				v.Runs.AwaitingApproval++
			}
		} else {
			v.Runs.InProgress++
			// Track the most recent in-flight run for the UI heartbeat.
			prev, has := latestInFlight[t.agentID]
			if !has || t.sp.StartedAt.After(prev) {
				latestInFlight[t.agentID] = t.sp.StartedAt
				v.InFlightRunID = t.sp.RunID
				v.InFlightState = t.sp.State
				v.InFlightAgeSec = int(time.Now().UTC().Sub(t.sp.StartedAt).Seconds())
			}
		}
		if t.sp.StartedAt.IsZero() {
			continue
		}
		stamp := t.sp.StartedAt.Format("2006-01-02T15:04:05Z07:00")
		if stamp > v.LastActive {
			v.LastActive = stamp
		}
	}

	// Step 3: agents known only via memory (no runs yet).
	for _, agentID := range s.mem.AgentsTenant(ctx, tenantID) {
		if _, ok := seen[agentID]; !ok {
			meta, hasMeta := agentMeta[agentID]
			v := &AgentView{
				AgentID: agentID,
				Name:    agentID,
				Status:  "active",
				Memory:  map[memory.State]int{},
			}
			if hasMeta {
				v.Name = meta.Name
				v.Description = meta.Description
				v.Status = meta.Status
			}
			seen[agentID] = v
		}
	}

	out := make([]AgentView, 0, len(seen))
	for _, v := range seen {
		v.Memory = s.mem.CountByStateTenant(ctx, tenantID, v.AgentID)
		for _, n := range v.Memory {
			v.MemoryTotal += n
		}
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

// GetAgent returns one agent view, or ErrAgentNotFound.
var ErrAgentNotFound = errors.New("service: agent not found")

func (s *Service) GetAgent(ctx context.Context, agentID string) (*AgentView, error) {
	return s.GetAgentForTenant(ctx, "", agentID)
}

func (s *Service) GetAgentForTenant(ctx context.Context, tenantID, agentID string) (*AgentView, error) {
	for _, v := range s.ListAgentsForTenant(ctx, tenantID) {
		if v.AgentID == agentID {
			return &v, nil
		}
	}
	return nil, ErrAgentNotFound
}

// GetMemory returns all (non-erased) records owned by one agent.
// Hard isolation: there is no overload that accepts a different agentID.
// Returns an empty slice (never nil) for unknown agents — guarantees the
// API surface always serializes as a JSON array, not null.
func (s *Service) GetMemory(ctx context.Context, agentID string) []*memory.Record {
	return s.GetMemoryForTenant(ctx, "", agentID)
}

func (s *Service) GetMemoryForTenant(ctx context.Context, tenantID, agentID string) []*memory.Record {
	records := s.mem.ListTenant(ctx, tenantID, agentID, false)
	if records == nil {
		return []*memory.Record{}
	}
	return records
}

// CountMemoryByState returns the per-state histogram for an agent.
// Returns an empty histogram (all zeros) for unknown agents — never nil.
func (s *Service) CountMemoryByState(ctx context.Context, agentID string) map[memory.State]int {
	return s.CountMemoryByStateForTenant(ctx, "", agentID)
}

func (s *Service) CountMemoryByStateForTenant(ctx context.Context, tenantID, agentID string) map[memory.State]int {
	return s.mem.CountByStateTenant(ctx, tenantID, agentID)
}

// ErrForbiddenWrite is returned when a caller tries to write memory on
// behalf of an agent other than itself. In Phase 0, the X-Actor-AgentID
// header MUST equal the {id} path segment. Multi-tenant / admin overrides
// land in Phase 1.
var ErrForbiddenWrite = errors.New("service: agent can only write its own memory")

// ErrEmptyMemory is returned when a write is attempted with no content.
var ErrEmptyMemory = errors.New("service: memory content required")

// ErrContentTooShort is returned when a write's content is below the byte
// floor. Phase 0 floor is 20 bytes. The floor exists because an LLM
// self-summary shorter than that is almost certainly noise — "x", "ok",
// "test" — and we never want a real audit trail polluted with such entries.
var ErrContentTooShort = errors.New("service: memory content must be at least 20 bytes")

// minMemoryContentBytes is the byte floor for a self-written memory record.
const minMemoryContentBytes = 20

// WriteMemory lets an agent write a new memory record to its own private
// store. Three invariants enforced:
//
//  1. callerAgentID == targetAgentID — hard isolation. No impersonation.
//  2. State is forced to StateActive. The lifecycle is owned by the agent,
//     but a fresh record always starts in the active bucket; transitions
//     to review/compressed/expired happen via a separate pipeline (Phase 1+).
//  3. The record's AgentID is taken from the target (which equals caller).
//
// Returns the freshly written record (with assigned ID and CreatedAt).
func (s *Service) WriteMemory(ctx context.Context, callerAgentID, targetAgentID, content, sourceRun string) (*memory.Record, error) {
	return s.WriteMemoryForTenant(ctx, "", callerAgentID, targetAgentID, content, sourceRun)
}

func (s *Service) WriteMemoryForTenant(ctx context.Context, tenantID, callerAgentID, targetAgentID, content, sourceRun string) (*memory.Record, error) {
	// Auth check FIRST. Never reveal length rules to unauthorized callers.
	if callerAgentID == "" || targetAgentID == "" {
		return nil, ErrForbiddenWrite
	}
	if callerAgentID != targetAgentID {
		return nil, ErrForbiddenWrite
	}
	if content == "" {
		return nil, ErrEmptyMemory
	}
	if len(content) < minMemoryContentBytes {
		return nil, ErrContentTooShort
	}
	r := &memory.Record{
		TenantID:  tenantID,
		AgentID:   targetAgentID,
		Content:   content,
		SourceRun: sourceRun,
		State:     memory.StateActive,
	}
	if err := s.mem.Write(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

func spanTenant(sp *span.Span) string {
	var in struct {
		Context struct {
			TenantID string `json:"tenant_id"`
		} `json:"context"`
	}
	_ = json.Unmarshal(sp.Input, &in)
	return in.Context.TenantID
}

func spanAgent(sp *span.Span) string {
	var in struct {
		Actor struct {
			AgentID string `json:"agent_id"`
		} `json:"actor"`
	}
	_ = json.Unmarshal(sp.Input, &in)
	return in.Actor.AgentID
}

func (s *Service) allSpans(ctx context.Context) []*span.Span {
	mw, ok := s.writer.(*kernel.MemorySpanWriter)
	if !ok {
		return nil
	}
	return mw.All(ctx, "")
}
