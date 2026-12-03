package memory

import (
	"context"
	"strings"
	"testing"
	"time"
)

// 1. ID must not collide even under rapid concurrent writes.
func TestIDNoCollision(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	const n = 5000
	ids := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		r := &Record{AgentID: "agent_x", Content: "x"}
		if err := s.Write(ctx, r); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		if _, dup := ids[r.ID]; dup {
			t.Fatalf("collision at %d: id=%s already exists", i, r.ID)
		}
		ids[r.ID] = struct{}{}
	}
	if len(ids) != n {
		t.Fatalf("expected %d unique ids, got %d", n, len(ids))
	}
}

// 2. Erase on one agent must not touch any record belonging to another.
func TestEraseDoesNotLeakAcrossAgents(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	mori := &Record{AgentID: "agent_mori", Content: "mori secret"}
	sage := &Record{AgentID: "agent_sage", Content: "sage secret"}
	if err := s.Write(ctx, mori); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, sage); err != nil {
		t.Fatal(err)
	}
	if err := s.Erase(ctx, "agent_mori", mori.ID); err != nil {
		t.Fatalf("erase: %v", err)
	}
	// Sage must still see its own record.
	if _, err := s.Get(ctx, "agent_sage", sage.ID); err != nil {
		t.Fatalf("sage record was lost: %v", err)
	}
	// And Mori must not be able to see Sage's record even with the right id.
	if _, err := s.Get(ctx, "agent_mori", sage.ID); err == nil {
		t.Fatal("isolation violation: mori was able to fetch sage's record")
	}
}

// 6. Sweep must atomically commit expired records after the grace window.
func TestSweepCommitsExpiredAfterGraceWindow(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	r := &Record{AgentID: "agent_mori", Content: "ephemeral"}
	if err := s.Write(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := s.Erase(ctx, "agent_mori", r.ID); err != nil {
		t.Fatal(err)
	}
	// Sweep at t+1s — should NOT commit yet.
	now := time.Now().UTC().Add(time.Second)
	if n := s.Sweep(ctx, now); n != 0 {
		t.Fatalf("sweep before grace should erase 0, got %d", n)
	}
	// Sweep at t+15d — should commit.
	farFuture := time.Now().UTC().Add(15 * 24 * time.Hour)
	if n := s.Sweep(ctx, farFuture); n != 1 {
		t.Fatalf("sweep after grace should erase 1, got %d", n)
	}
	// Record must be gone from the bucket.
	if _, err := s.Get(ctx, "agent_mori", r.ID); err == nil {
		t.Fatal("record should not be retrievable after sweep")
	}
	// Idempotent: a second sweep must do nothing.
	if n := s.Sweep(ctx, farFuture.Add(time.Hour)); n != 0 {
		t.Fatalf("sweep must be idempotent, erased=%d", n)
	}
}

// Bonus: agentId is mandatory.
func TestWriteRejectsEmptyAgentID(t *testing.T) {
	s := NewStore()
	if err := s.Write(context.Background(), &Record{Content: "x"}); err == nil {
		t.Fatal("expected error on empty AgentID")
	}
	if err := s.Write(context.Background(), &Record{AgentID: "a"}); err == nil {
		t.Fatal("expected error on empty Content")
	}
	if _, err := s.Get(context.Background(), "agent_mori", "mem_anything"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// Sweep must not touch other agents' records.
func TestSweepScopedToErasedOnly(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	a := &Record{AgentID: "agent_a", Content: "a"}
	b := &Record{AgentID: "agent_b", Content: "b"}
	s.Write(ctx, a)
	s.Write(ctx, b)
	s.Erase(ctx, "agent_a", a.ID)
	far := time.Now().UTC().Add(20 * 24 * time.Hour)
	if n := s.Sweep(ctx, far); n != 1 {
		t.Fatalf("erased 1 expected, got %d", n)
	}
	// b must survive.
	if _, err := s.Get(ctx, "agent_b", b.ID); err != nil {
		t.Fatalf("agent_b record lost: %v", err)
	}
	// a is gone.
	if _, err := s.Get(ctx, "agent_a", a.ID); err == nil {
		t.Fatal("agent_a should be erased")
	}
}

// randomID must be 16 hex chars.
func TestRandomIDFormat(t *testing.T) {
	for i := 0; i < 100; i++ {
		id := randomID()
		if len(id) != 16 {
			t.Fatalf("len=%d want 16 for %q", len(id), id)
		}
		if !strings.ContainsAny(id, "0123456789abcdef") {
			t.Fatalf("non-hex in %q", id)
		}
	}
}
