// Package checkpoint persists the state of a Span so the kernel can replay
// or recover from a precise point. Phase 0 ships an in-memory store.
// Phase 1 swaps in PostgreSQL behind the same Store interface.
package checkpoint

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"orbit-runtime/internal/span"
)

type Store interface {
	Save(ctx context.Context, cpID string, sp *span.Span) error
	Load(ctx context.Context, cpID string) (*span.Span, error)
}

// MemoryStore is goroutine-safe. Lost on process exit. For Phase 0 only.
type MemoryStore struct {
	mu   sync.RWMutex
	data map[string]*span.Span
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{data: map[string]*span.Span{}}
}

func (m *MemoryStore) Save(ctx context.Context, cpID string, sp *span.Span) error {
	if cpID == "" {
		return fmt.Errorf("checkpoint: empty cpID")
	}
	if sp == nil {
		return fmt.Errorf("checkpoint: nil span")
	}
	// Defensive copy so caller mutations don't poison stored state.
	buf, err := json.Marshal(sp)
	if err != nil {
		return fmt.Errorf("checkpoint: marshal: %w", err)
	}
	var clone span.Span
	if err := json.Unmarshal(buf, &clone); err != nil {
		return fmt.Errorf("checkpoint: unmarshal clone: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[cpID] = &clone
	return nil
}

func (m *MemoryStore) Load(ctx context.Context, cpID string) (*span.Span, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sp, ok := m.data[cpID]
	if !ok {
		return nil, fmt.Errorf("checkpoint: %s not found", cpID)
	}
	clone := *sp
	return &clone, nil
}

// IDs returns all stored checkpoint IDs (for debugging / tests).
func (m *MemoryStore) IDs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.data))
	for k := range m.data {
		out = append(out, k)
	}
	return out
}
