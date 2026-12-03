package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/memory"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/service"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
)

// end-to-end: frontend → real api.Server → real service → real memory store
func newAPIServer(t *testing.T) (*httptest.Server, *memory.Store) {
	t.Helper()
	writer := kernel.NewMemorySpanWriter()
	mem := memory.NewStore()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := skill.NewGateway()
	cp := checkpoint.NewMemoryStore()
	svc := service.New(log, policy.NewDefault(), gw, cp, writer, mem)
	srv := New(svc, log)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, mem
}

// Frontend's MemoryWriter sends POST /api/agents/{id}/memory with the
// X-Actor-AgentID header pre-set to the agent's own id (it is hardcoded in
// memory-writer.tsx). This test simulates that exact wire shape and asserts:
//
//  1. The X-Actor-AgentID header is required (no header → 401).
//  2. X-Actor-AgentID must equal the path id (mismatch → 403).
//  3. Empty content → 422.
//  4. Valid request → 201, state forced to "active", record visible to that
//     agent only.
func TestWriteMemoryViaHTTP(t *testing.T) {
	ts, mem := newAPIServer(t)

	// 1. Missing header
	r := mustPost(t, ts.URL+"/api/agents/agent_mori/memory", "", `{"content":"x"}`)
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing header: want 401, got %d", r.StatusCode)
	}
	r.Body.Close()

	// 2. Cross-agent attempt
	r = mustPostWithActor(t, ts.URL+"/api/agents/agent_sage/memory", "agent_mori", `{"content":"hostile"}`)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-agent: want 403, got %d", r.StatusCode)
	}
	r.Body.Close()

	// 3. Empty content
	r = mustPostWithActor(t, ts.URL+"/api/agents/agent_mori/memory", "agent_mori", `{"content":""}`)
	if r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("empty content: want 422, got %d", r.StatusCode)
	}
	r.Body.Close()

	// 4. Happy path
	r = mustPostWithActor(t, ts.URL+"/api/agents/agent_mori/memory", "agent_mori", `{"content":"Mori 自我总结：v0.5 draft 已纳入 funnel 预检。","source_run":"run_01J4K0"}`)
	if r.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(r.Body)
		t.Fatalf("valid: want 201, got %d body=%s", r.StatusCode, string(body))
	}
	var body struct {
		Record *memory.Record `json:"record"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if body.Record == nil {
		t.Fatal("response missing record")
	}
	if body.Record.State != memory.StateActive {
		t.Fatalf("state must be forced to active, got %q", body.Record.State)
	}
	if body.Record.AgentID != "agent_mori" {
		t.Fatalf("agent_id must be mori, got %q", body.Record.AgentID)
	}
	// The record is visible via the GET endpoint for the same agent.
	recs := mem.List(context.Background(), "agent_mori", false)
	if len(recs) != 1 {
		t.Fatalf("expected 1 record in mori's bucket, got %d", len(recs))
	}
	// And it is NOT visible to sage.
	sageRecs := mem.List(context.Background(), "agent_sage", false)
	if len(sageRecs) != 0 {
		t.Fatalf("sage's bucket must remain empty, got %d", len(sageRecs))
	}
}

func mustPost(t *testing.T, url, actor, body string) *http.Response {
	t.Helper()
	return mustPostWithActor(t, url, actor, body)
}

func mustPostWithActor(t *testing.T, url, actor, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Actor-AgentID", actor)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// The InProgress bucket must be reachable from a non-terminal root span.
// Without this, the UI's "in_progress" tile is permanently zero and we
// never know if the bucket works.
func TestInProgressVisibility(t *testing.T) {
	writer := kernel.NewMemorySpanWriter()
	mem := memory.NewStore()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(log, policy.NewDefault(), skill.NewGateway(), checkpoint.NewMemoryStore(), writer, mem)

	// Seed 3 spans for the same run, with the most-recent being non-terminal.
	in, _ := json.Marshal(map[string]any{
		"actor": map[string]string{"agent_id": "agent_mori"},
	})
	for _, st := range []span.State{span.StateCreated, span.StateContextReady, span.StateToolExecuting} {
		err := writer.Write(context.Background(), &span.Span{
			ID:        "sp_" + string(st),
			RunID:     "run_live",
			Kind:      "intent",
			State:     st,
			Input:     in,
			StartedAt: time.Now().UTC(),
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	agents := svc.ListAgents(context.Background())
	if len(agents) != 1 {
		t.Fatalf("want 1 agent, got %d", len(agents))
	}
	got := agents[0].Runs
	if got.InProgress != 1 {
		t.Fatalf("InProgress bucket must be 1, got %d (full: %+v)", got.InProgress, got)
	}
	if got.Total != 1 {
		t.Fatalf("Total must be 1, got %d", got.Total)
	}
	if got.Done+got.Failed+got.AwaitingApproval != 0 {
		t.Fatalf("no halted runs, but got %+v", got)
	}
}

// Sanity: ensure Server.Handler exposes the POST route.
func TestRoutesRegistered(t *testing.T) {
	ts, _ := newAPIServer(t)
	r, err := http.Post(ts.URL+"/api/agents/agent_x/memory", "application/json", bytes.NewBufferString("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	// 401 (no header) is the success path — proves the route exists.
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST route not registered, got %d", r.StatusCode)
	}
}

// Content shorter than 20 bytes must be rejected at the HTTP boundary, even
// when the caller is the legitimate agent. Auth check happens first, then
// the length floor — 19-byte content from the right agent returns 422.
func TestMinContentLengthEnforced(t *testing.T) {
	ts, _ := newAPIServer(t)

	// 19-byte content from the right agent → 422 (auth passes, length fails)
	r := mustPostWithActor(t, ts.URL+"/api/agents/agent_mori/memory", "agent_mori",
		`{"content":"1234567890123456789"}`) // 19 bytes
	if r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("19 bytes: want 422, got %d", r.StatusCode)
	}
	r.Body.Close()

	// 20-byte content from the right agent → 201
	r = mustPostWithActor(t, ts.URL+"/api/agents/agent_mori/memory", "agent_mori",
		`{"content":"12345678901234567890"}`) // 20 bytes
	if r.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(r.Body)
		t.Fatalf("20 bytes: want 201, got %d body=%s", r.StatusCode, string(body))
	}
	r.Body.Close()

	// Cross-agent 7-byte content → 403 (NOT 422) — auth must beat length.
	r = mustPostWithActor(t, ts.URL+"/api/agents/agent_sage/memory", "agent_mori",
		`{"content":"short"}`)
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-agent short: want 403 (auth first), got %d", r.StatusCode)
	}
	r.Body.Close()
}
