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

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/credential"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/memory"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/service"
	"orbit-runtime/internal/skill"
)

type apiFakeRuntime struct{}

func (apiFakeRuntime) Status(tenantID, workspaceID string) enterprise.RuntimeStatus {
	return enterprise.RuntimeStatus{State: enterprise.RuntimeReady, TenantID: tenantID, WorkspaceID: workspaceID}
}
func (apiFakeRuntime) Prompt(context.Context, string, string, string, string, func(enterprise.SessionEvent) error) (string, int, error) {
	return "ok", 1, nil
}
func (apiFakeRuntime) Close(context.Context) error                { return nil }
func (apiFakeRuntime) ReloadTenant(context.Context, string) error { return nil }

func newEnterpriseAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(log, policy.NewDefault(), skill.NewGateway(), checkpoint.NewMemoryStore(), kernel.NewMemorySpanWriter(), memory.NewStore())
	store, err := enterprise.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	credentialStore, err := credential.NewStore(t.TempDir(), bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	control := enterprise.NewControllerWithCredentials(store, apiFakeRuntime{}, credentialStore, "qwen", "model")
	ts := httptest.NewServer(NewWithTasksAndEnterprise(svc, log, nil, control).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestCredentialAPIIsWriteOnlyAndTenantScoped(t *testing.T) {
	ts := newEnterpriseAPIServer(t)
	put := requestJSON(t, http.MethodPut, ts.URL+"/api/credentials/qwen", "tenant_demo", `{
		"api_key":"secret-never-returned-7788",
		"base_url":"https://example.com/compatible-mode/v1",
		"model":"qwen-test",
		"label":"Qwen QA"
	}`)
	putBody, _ := io.ReadAll(put.Body)
	put.Body.Close()
	if put.StatusCode != http.StatusOK || bytes.Contains(putBody, []byte("secret-never-returned")) || !bytes.Contains(putBody, []byte("••••7788")) {
		t.Fatalf("unsafe credential PUT response: %d %s", put.StatusCode, putBody)
	}

	list := requestJSON(t, http.MethodGet, ts.URL+"/api/credentials", "tenant_demo", "")
	listBody, _ := io.ReadAll(list.Body)
	list.Body.Close()
	if list.StatusCode != http.StatusOK || bytes.Contains(listBody, []byte("secret-never-returned")) {
		t.Fatalf("unsafe credential list response: %d %s", list.StatusCode, listBody)
	}

	tenantResp := requestJSON(t, http.MethodPost, ts.URL+"/api/tenants", "", `{"name":"Credential Other"}`)
	var other enterprise.Tenant
	if err := json.NewDecoder(tenantResp.Body).Decode(&other); err != nil {
		t.Fatal(err)
	}
	tenantResp.Body.Close()
	otherList := requestJSON(t, http.MethodGet, ts.URL+"/api/credentials", other.ID, "")
	var payload struct {
		Count int `json:"count"`
	}
	if err := json.NewDecoder(otherList.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	otherList.Body.Close()
	if payload.Count != 0 {
		t.Fatalf("cross-tenant credential metadata leaked: %+v", payload)
	}

	deleted := requestJSON(t, http.MethodDelete, ts.URL+"/api/credentials/qwen", "tenant_demo", "")
	deleted.Body.Close()
	if deleted.StatusCode != http.StatusNoContent {
		t.Fatalf("delete credential: want 204, got %d", deleted.StatusCode)
	}
	afterDelete := requestJSON(t, http.MethodGet, ts.URL+"/api/credentials", "tenant_demo", "")
	if err := json.NewDecoder(afterDelete.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	afterDelete.Body.Close()
	if payload.Count != 0 {
		t.Fatalf("credential remained after delete: %+v", payload)
	}
}

func TestEnterpriseRoutesRequireTenantIdentity(t *testing.T) {
	ts := newEnterpriseAPIServer(t)
	resp, err := http.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing tenant header: want 401, got %d", resp.StatusCode)
	}
}

func TestSessionCannotBeReadThroughAnotherTenant(t *testing.T) {
	ts := newEnterpriseAPIServer(t)
	created := requestJSON(t, http.MethodPost, ts.URL+"/api/sessions", "tenant_demo", `{"title":"private"}`)
	if created.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(created.Body)
		t.Fatalf("create session: %d %s", created.StatusCode, body)
	}
	var session enterprise.Session
	if err := json.NewDecoder(created.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	created.Body.Close()

	tenantResp := requestJSON(t, http.MethodPost, ts.URL+"/api/tenants", "", `{"name":"Other"}`)
	var other enterprise.Tenant
	if err := json.NewDecoder(tenantResp.Body).Decode(&other); err != nil {
		t.Fatal(err)
	}
	tenantResp.Body.Close()

	read := requestJSON(t, http.MethodGet, ts.URL+"/api/sessions/"+session.ID, other.ID, "")
	defer read.Body.Close()
	if read.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-tenant read: want 404, got %d", read.StatusCode)
	}
}

func requestJSON(t *testing.T, method, url, tenantID, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if tenantID != "" {
		req.Header.Set("X-Orbit-Tenant-ID", tenantID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}
