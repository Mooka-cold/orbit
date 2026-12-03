package runtimeadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Remote implements Orbit's small vendor-neutral Runtime Worker protocol.
// A Claude Code, Codex, or internal agent worker can implement these two
// endpoints without adopting Orbit's storage or orchestration model.
type Remote struct {
	id, name, baseURL, token string
	capabilities             Capabilities
	client                   *http.Client
}

func NewRemote(id, name, baseURL, token string, capabilities Capabilities) (*Remote, error) {
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("invalid remote runtime URL")
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(token) == "" {
		return nil, errors.New("remote runtime id and token are required")
	}
	return &Remote{id: id, name: name, baseURL: parsed.String(), token: token, capabilities: capabilities, client: &http.Client{Timeout: 32 * time.Minute}}, nil
}

func (r *Remote) Descriptor(ctx context.Context, tenantID, workspaceID string) Descriptor {
	var output Descriptor
	path := "/v1/runtime/status?tenant_id=" + url.QueryEscape(tenantID) + "&workspace_id=" + url.QueryEscape(workspaceID)
	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := r.request(statusCtx, http.MethodGet, path, nil, &output); err != nil {
		return Descriptor{ID: r.id, DisplayName: r.name, State: StateDegraded, ExecutionHost: r.baseURL, Capabilities: r.capabilities, LastError: err.Error()}
	}
	output.ID, output.DisplayName = r.id, r.name
	if output.Capabilities == (Capabilities{}) {
		output.Capabilities = r.capabilities
	}
	return output
}

func (r *Remote) Execute(ctx context.Context, input ExecuteRequest) (*ExecuteResult, error) {
	var output ExecuteResult
	if err := r.request(ctx, http.MethodPost, "/v1/runtime/execute", input, &output); err != nil {
		return nil, err
	}
	output.Engine = r.id
	return &output, nil
}

func (r *Remote) request(ctx context.Context, method, path string, input, output any) error {
	var body bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&body).Encode(input); err != nil {
			return err
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, r.baseURL+path, &body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+r.token)
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := r.client.Do(request)
	if err != nil {
		return fmt.Errorf("remote runtime unavailable: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(response.Body).Decode(&failure)
		if failure.Error == "" {
			failure.Error = response.Status
		}
		return errors.New(failure.Error)
	}
	if output != nil {
		return json.NewDecoder(response.Body).Decode(output)
	}
	return nil
}
