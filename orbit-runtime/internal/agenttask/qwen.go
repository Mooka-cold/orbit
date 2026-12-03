package agenttask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type QwenPlanner struct {
	BaseURL string
	APIKey  string
	Model   string
	Client  *http.Client
}

func NewQwenPlanner(baseURL, apiKey, model string) (*QwenPlanner, error) {
	baseURL, apiKey, model = strings.TrimRight(strings.TrimSpace(baseURL), "/"), strings.TrimSpace(apiKey), strings.TrimSpace(model)
	if baseURL == "" || apiKey == "" || model == "" {
		return nil, errors.New("QWEN_BASE_URL, QWEN_API_KEY and QWEN_MODEL are required")
	}
	return &QwenPlanner{BaseURL: baseURL, APIKey: apiKey, Model: model, Client: &http.Client{Timeout: 120 * time.Second}}, nil
}

func (p *QwenPlanner) Name() string { return p.Model }

func (p *QwenPlanner) Plan(ctx context.Context, prompt string) ([]string, error) {
	payload := map[string]any{
		"model": p.Model,
		"messages": []map[string]string{
			{"role": "system", "content": `You are a task planner for a locked-down Alpine Linux sandbox. Return ONLY JSON: {"steps":["shell command", ...]}. Produce 1-12 small, sequential, idempotent shell steps. The shared working directory is /workspace. Network is disabled. Use only sh, bash, coreutils, curl, and jq. Never request credentials, mount paths, Docker access, privilege escalation, background daemons, or destructive host operations.`},
			{"role": "user", "content": prompt},
		},
		"response_format": map[string]string{"type": "json_object"},
		"temperature":     0.1,
		"enable_thinking": false,
		"max_tokens":      1200,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("qwen request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("qwen returned HTTP %d: %s", resp.StatusCode, redactProviderError(raw))
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("decode qwen response: %w", err)
	}
	if len(result.Choices) == 0 {
		return nil, errors.New("qwen returned no choices")
	}
	content := strings.TrimSpace(result.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	var plan struct {
		Steps []string `json:"steps"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &plan); err != nil {
		return nil, fmt.Errorf("decode qwen plan: %w", err)
	}
	plan.Steps = cleanSteps(plan.Steps)
	if len(plan.Steps) == 0 || len(plan.Steps) > 12 {
		return nil, fmt.Errorf("qwen plan must contain 1-12 steps, got %d", len(plan.Steps))
	}
	for _, step := range plan.Steps {
		if len(step) > 4096 {
			return nil, errors.New("qwen step exceeds 4096 bytes")
		}
	}
	return plan.Steps, nil
}

func redactProviderError(raw []byte) string {
	var v struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(raw, &v) == nil && (v.Message != "" || v.Code != "") {
		return strings.TrimSpace(v.Code + " " + v.Message)
	}
	return "provider error"
}
