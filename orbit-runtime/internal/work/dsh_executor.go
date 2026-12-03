package work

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

type AgentExecutor interface {
	ExecuteAgent(context.Context, AgentExecutionRequest) (*AgentExecutionResult, error)
}

type RemoteAgentExecutor struct {
	baseURL string
	token   string
	client  *http.Client
}

const agentExecutionTimeout = 32 * time.Minute

func NewRemoteAgentExecutor(baseURL, token string) (*RemoteAgentExecutor, error) {
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("invalid Orbit control URL")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("Orbit internal token is required")
	}
	return &RemoteAgentExecutor{baseURL: parsed.String(), token: token, client: &http.Client{Timeout: agentExecutionTimeout}}, nil
}

func (e *RemoteAgentExecutor) ExecuteAgent(ctx context.Context, input AgentExecutionRequest) (*AgentExecutionResult, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/internal/runtime/execute", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Orbit control plane unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var failure struct {
			Error  string                `json:"error"`
			Result *AgentExecutionResult `json:"result,omitempty"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&failure)
		if failure.Error == "" {
			failure.Error = resp.Status
		}
		return failure.Result, errors.New(failure.Error)
	}
	var result AgentExecutionResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return &result, nil
}
