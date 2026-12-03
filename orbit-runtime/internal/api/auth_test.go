package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"orbit-runtime/internal/auth"
	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/memory"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/service"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
)

func TestLoginSessionOverridesForgedTenantHeaderAndFiltersAgents(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	writer := kernel.NewMemorySpanWriter()
	svc := service.New(log, policy.NewDefault(), skill.NewGateway(), checkpoint.NewMemoryStore(), writer, memory.NewStore())
	root := t.TempDir()
	enterpriseStore, err := enterprise.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	other, err := enterpriseStore.CreateTenant(enterprise.CreateTenantRequest{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	identities, err := auth.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	control := enterprise.NewController(enterpriseStore, apiFakeRuntime{}, "model")
	handler := NewEnterpriseServer(svc, log, nil, control, identities).Handler()
	writeTenantSpan(t, writer, "tenant_demo", "agent_demo", "run_demo")
	writeTenantSpan(t, writer, other.ID, "agent_other", "run_other")

	setup := serveJSON(handler, http.MethodPost, "/api/auth/setup", `{"tenant_id":"tenant_demo","email":"admin@example.com","name":"Admin","password":"secure-password-123"}`, nil)
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup %d %s", setup.Code, setup.Body.String())
	}
	cookie := setup.Result().Cookies()[0]
	request := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
	request.AddCookie(cookie)
	request.Header.Set("X-Orbit-Tenant-ID", other.ID)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte("agent_demo")) || bytes.Contains(response.Body.Bytes(), []byte("agent_other")) {
		t.Fatalf("tenant isolation failed: %d %s", response.Code, response.Body.String())
	}

	unauth := serveJSON(handler, http.MethodGet, "/api/agents", "", nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth agents status=%d", unauth.Code)
	}
	forgedRun := httptest.NewRequest(http.MethodGet, "/api/runs/run_other", nil)
	forgedRun.AddCookie(cookie)
	forgedRun.Header.Set("X-Orbit-Tenant-ID", other.ID)
	forgedResponse := httptest.NewRecorder()
	handler.ServeHTTP(forgedResponse, forgedRun)
	if forgedResponse.Code != http.StatusNotFound {
		t.Fatalf("cross tenant run exposed: %d %s", forgedResponse.Code, forgedResponse.Body.String())
	}
}

func writeTenantSpan(t *testing.T, writer *kernel.MemorySpanWriter, tenantID, agentID, runID string) {
	t.Helper()
	input, _ := json.Marshal(map[string]any{"actor": map[string]string{"agent_id": agentID}, "context": map[string]string{"tenant_id": tenantID}})
	now := time.Now().UTC()
	if err := writer.Write(context.Background(), &span.Span{ID: "sp_" + runID, RunID: runID, Kind: "intent", State: span.StateDone, Input: input, StartedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func serveJSON(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
