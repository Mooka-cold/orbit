package enterprise

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RemoteRuntime keeps the Control API independent from the process that owns
// DSH. The internal protocol deliberately transports durable whole events,
// never credentials or filesystem paths.
type RemoteRuntime struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewRemoteRuntime(baseURL, token string) (*RemoteRuntime, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("invalid remote runtime URL")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("remote runtime token is required")
	}
	return &RemoteRuntime{baseURL: u.String(), token: token, client: &http.Client{Timeout: 190 * time.Second}}, nil
}

func (r *RemoteRuntime) request(ctx context.Context, method, path string, input, output any) error {
	var body bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&body).Encode(input); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, r.baseURL+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("runtime worker unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&failure)
		if failure.Error == "" {
			failure.Error = resp.Status
		}
		return errors.New(failure.Error)
	}
	if output != nil {
		return json.NewDecoder(resp.Body).Decode(output)
	}
	return nil
}

func (r *RemoteRuntime) Status(tenantID, workspaceID string) RuntimeStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var status RuntimeStatus
	query := "?tenant_id=" + url.QueryEscape(tenantID) + "&workspace_id=" + url.QueryEscape(workspaceID)
	if err := r.request(ctx, http.MethodGet, "/internal/runtime/status"+query, nil, &status); err != nil {
		return RuntimeStatus{State: RuntimeDegraded, TenantID: tenantID, WorkspaceID: workspaceID, LastError: err.Error(), PinnedDSH: PinnedDSHVersion}
	}
	return status
}

func (r *RemoteRuntime) Prompt(ctx context.Context, tenantID, workspaceID, sessionID, content string, sink func(SessionEvent) error) (string, int, error) {
	request := struct {
		TenantID, WorkspaceID, SessionID, Content string
	}{tenantID, workspaceID, sessionID, content}
	var response struct {
		Response   string         `json:"response"`
		Generation int            `json:"generation"`
		Events     []SessionEvent `json:"events"`
	}
	if err := r.request(ctx, http.MethodPost, "/internal/runtime/prompt", request, &response); err != nil {
		return "", 0, err
	}
	for _, event := range response.Events {
		if sink != nil {
			if err := sink(event); err != nil {
				return "", response.Generation, err
			}
		}
	}
	return response.Response, response.Generation, nil
}

func (r *RemoteRuntime) ReloadTenant(ctx context.Context, tenantID string) error {
	return r.request(ctx, http.MethodPost, "/internal/runtime/reload", map[string]string{"tenant_id": tenantID}, nil)
}

func (r *RemoteRuntime) Close(context.Context) error { return nil }

// RuntimeHandler is the private HTTP surface exposed by orbit-runtime-worker.
// It is intentionally not tenant-authenticated: callers must possess the
// deployment-scoped internal token and it is never published by Compose.
func RuntimeHandler(runtime Runtime, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeRuntimeJSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /internal/runtime/status", func(w http.ResponseWriter, req *http.Request) {
		writeRuntimeJSON(w, 200, runtime.Status(req.URL.Query().Get("tenant_id"), req.URL.Query().Get("workspace_id")))
	})
	mux.HandleFunc("POST /internal/runtime/prompt", func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			TenantID    string `json:"TenantID"`
			WorkspaceID string `json:"WorkspaceID"`
			SessionID   string `json:"SessionID"`
			Content     string `json:"Content"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 2<<20)).Decode(&input); err != nil {
			writeRuntimeJSON(w, 400, map[string]string{"error": "invalid prompt payload"})
			return
		}
		events := []SessionEvent{}
		response, generation, err := runtime.Prompt(req.Context(), input.TenantID, input.WorkspaceID, input.SessionID, input.Content, func(event SessionEvent) error {
			events = append(events, event)
			return nil
		})
		if err != nil {
			writeRuntimeJSON(w, 422, map[string]string{"error": err.Error()})
			return
		}
		writeRuntimeJSON(w, 200, map[string]any{"response": response, "generation": generation, "events": events})
	})
	mux.HandleFunc("POST /internal/runtime/reload", func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			TenantID string `json:"tenant_id"`
		}
		if err := json.NewDecoder(req.Body).Decode(&input); err != nil || input.TenantID == "" {
			writeRuntimeJSON(w, 400, map[string]string{"error": "tenant_id required"})
			return
		}
		if err := runtime.ReloadTenant(req.Context(), input.TenantID); err != nil {
			writeRuntimeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/healthz" {
			provided := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
			if len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
				writeRuntimeJSON(w, 401, map[string]string{"error": "unauthorized"})
				return
			}
		}
		mux.ServeHTTP(w, req)
	})
}

func writeRuntimeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
