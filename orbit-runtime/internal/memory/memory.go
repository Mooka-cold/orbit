// Package memory is the per-agent memory store.
//
// Key invariant: memory is owned by an agent, written by that agent (via LLM
// self-summarization in Phase 1+), and read only by that agent. There is no
// cross-agent memory read in Phase 0.
//
// The store keeps a 5-state lifecycle: active → review → compressed → expired → erased.
// Erasure is staged: a 14-day grace period where recall is locked but the
// record is recoverable. After that, atomic commit drops the record and all
// derived nodes (summary, embedding, cache, LoRA, eval sample).
package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"
)

type State string

const (
	StateActive     State = "active"
	StateReview     State = "review"
	StateCompressed State = "compressed"
	StateExpired    State = "expired"
	StateErased     State = "erased"
)

// Record is one memory written by an agent.
type Record struct {
	ID             string     `json:"id"`
	TenantID       string     `json:"tenant_id"`
	AgentID        string     `json:"agent_id"`
	Content        string     `json:"content"`
	SourceRun      string     `json:"source_run"`
	State          State      `json:"state"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	ErasedAt       *time.Time `json:"erased_at,omitempty"`
	RecallLockedAt *time.Time `json:"recall_locked_at,omitempty"`
}

// EraseOp is a 14-day reversible deletion of a single record.
type EraseOp struct {
	MemoryID         string
	RequestedAt      time.Time
	RecoverableUntil time.Time
}

// Store is the per-agent memory registry. One Store = one in-memory state.
type Store struct {
	mu     sync.RWMutex
	data   map[string]map[string]map[string]*Record // tenantID -> agentID -> memoryID -> record
	erases map[string]*EraseOp                      // memoryID -> pending erase
}

func NewStore() *Store {
	return &Store{
		data:   map[string]map[string]map[string]*Record{},
		erases: map[string]*EraseOp{},
	}
}

// Write inserts a record. Returns the assigned ID.
func (s *Store) Write(_ context.Context, r *Record) error {
	if r.AgentID == "" {
		return errors.New("memory: AgentID required")
	}
	if r.Content == "" {
		return errors.New("memory: Content required")
	}
	if r.ID == "" {
		r.ID = "mem_" + randomID()
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	if r.State == "" {
		r.State = StateActive
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tenant := r.TenantID
	byAgent, ok := s.data[tenant]
	if !ok {
		byAgent = map[string]map[string]*Record{}
		s.data[tenant] = byAgent
	}
	bucket, ok := byAgent[r.AgentID]
	if !ok {
		bucket = map[string]*Record{}
		byAgent[r.AgentID] = bucket
	}
	clone := *r
	bucket[r.ID] = &clone
	return nil
}

// List returns all records for an agent, sorted by CreatedAt desc.
// Optionally filtered by state. Erased records are excluded by default.
func (s *Store) List(_ context.Context, agentID string, includeErased bool) []*Record {
	return s.ListTenant(context.Background(), "", agentID, includeErased)
}

func (s *Store) ListTenant(_ context.Context, tenantID, agentID string, includeErased bool) []*Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket, ok := s.data[tenantID][agentID]
	if !ok {
		return nil
	}
	out := make([]*Record, 0, len(bucket))
	for _, r := range bucket {
		if !includeErased && r.State == StateErased {
			continue
		}
		clone := *r
		out = append(out, &clone)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// Get returns a single record by ID, scoped to an agent.
// Returns ErrNotFound if the record doesn't exist or belongs to a different agent.
// (This is the isolation invariant — a caller cannot pass a different agentID
// to bypass ownership.)
func (s *Store) Get(_ context.Context, agentID, memID string) (*Record, error) {
	return s.GetTenant(context.Background(), "", agentID, memID)
}

func (s *Store) GetTenant(_ context.Context, tenantID, agentID, memID string) (*Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket, ok := s.data[tenantID][agentID]
	if !ok {
		return nil, ErrNotFound
	}
	r, ok := bucket[memID]
	if !ok {
		return nil, ErrNotFound
	}
	clone := *r
	return &clone, nil
}

// Erase stages a 14-day reversible deletion.
// Phase 0: immediately marks State=expired and locks recall. Atomic commit
// (State=erased, drop from index) happens after the grace period.
func (s *Store) Erase(_ context.Context, agentID, memID string) error {
	return s.EraseTenant(context.Background(), "", agentID, memID)
}

func (s *Store) EraseTenant(_ context.Context, tenantID, agentID, memID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bucket, ok := s.data[tenantID][agentID]
	if !ok {
		return ErrNotFound
	}
	r, ok := bucket[memID]
	if !ok {
		return ErrNotFound
	}
	now := time.Now().UTC()
	r.State = StateExpired
	r.RecallLockedAt = &now
	until := now.Add(14 * 24 * time.Hour)
	r.ExpiresAt = &until
	s.erases[memID] = &EraseOp{
		MemoryID:         memID,
		RequestedAt:      now,
		RecoverableUntil: until,
	}
	return nil
}

// EraseAgent stages a 14-day reversible deletion of ALL records for an agent.
// Used when the agent itself is deleted.
func (s *Store) EraseAgent(_ context.Context, agentID string) (int, error) {
	return s.EraseTenantAgent(context.Background(), "", agentID)
}

func (s *Store) EraseTenantAgent(_ context.Context, tenantID, agentID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bucket, ok := s.data[tenantID][agentID]
	if !ok {
		return 0, nil
	}
	now := time.Now().UTC()
	until := now.Add(14 * 24 * time.Hour)
	count := 0
	for id, r := range bucket {
		r.State = StateExpired
		r.RecallLockedAt = &now
		r.ExpiresAt = &until
		s.erases[id] = &EraseOp{
			MemoryID:         id,
			RequestedAt:      now,
			RecoverableUntil: until,
		}
		count++
	}
	return count, nil
}

// CountByState returns a histogram of states for an agent.
func (s *Store) CountByState(_ context.Context, agentID string) map[State]int {
	return s.CountByStateTenant(context.Background(), "", agentID)
}

func (s *Store) CountByStateTenant(_ context.Context, tenantID, agentID string) map[State]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket, ok := s.data[tenantID][agentID]
	if !ok {
		return map[State]int{
			StateActive: 0, StateReview: 0, StateCompressed: 0,
			StateExpired: 0, StateErased: 0,
		}
	}
	out := map[State]int{
		StateActive: 0, StateReview: 0, StateCompressed: 0,
		StateExpired: 0, StateErased: 0,
	}
	for _, r := range bucket {
		out[r.State]++
	}
	return out
}

// Sweep atomically commits all records whose 14-day grace period has elapsed
// at the given "now" timestamp. Returns the number of records erased.
//
// After this call:
//   - the record is removed from the agent's bucket (atomic drop)
//   - the State is set to erased in a final read-only snapshot (kept for
//     audit up to one tick, then the bucket entry is gone)
//   - the pending EraseOp is removed from the erases index
//
// This is the only path that takes a record from expired → erased. Calling
// it more often than necessary is safe; it is idempotent.
func (s *Store) Sweep(_ context.Context, now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	erased := 0
	for memID, op := range s.erases {
		if op == nil || now.Before(op.RecoverableUntil) {
			continue
		}
		// Find the owning agent. EraseOp does not carry agentID, so we walk
		// every bucket once. Phase 0 cost is negligible.
		for _, byAgent := range s.data {
			for _, bucket := range byAgent {
				r, ok := bucket[memID]
				if !ok {
					continue
				}
				nowUTC := now.UTC()
				r.State = StateErased
				r.ErasedAt = &nowUTC
				delete(bucket, memID)
				erased++
				break
			}
		}
		delete(s.erases, memID)
	}
	return erased
}

// Agents returns the list of agent IDs that have at least one record.
func (s *Store) Agents(_ context.Context) []string {
	return s.AgentsTenant(context.Background(), "")
}

func (s *Store) AgentsTenant(_ context.Context, tenantID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.data[tenantID]))
	for agentID := range s.data[tenantID] {
		out = append(out, agentID)
	}
	sort.Strings(out)
	return out
}

var ErrNotFound = errors.New("memory: not found")

// randomID returns a 16-char hex suffix from crypto/rand. The previous
// time-based implementation collided when multiple records were written in
// the same nanosecond — which is exactly what the seed loop does — and the
// collision leaked across agents. crypto/rand is non-deterministic, which
// Phase 0 does not need (records aren't persisted across restarts yet).
func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is unrecoverable in any sane deployment.
		// Fall back to time+counter, never to a stable empty string.
		return fallbackID()
	}
	return hex.EncodeToString(b[:])
}

var fallbackCounter uint64

func fallbackID() string {
	fallbackCounter++
	return time.Now().UTC().Format("150405") + "-" + leftPadUint(fallbackCounter)
}

func leftPadUint(n uint64) string {
	const hex = "0123456789abcdef"
	b := make([]byte, 16)
	for i := range b {
		b[i] = hex[n>>uint(i*4)&0xf]
	}
	return string(b)
}
