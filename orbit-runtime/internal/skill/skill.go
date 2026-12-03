// Package skill is the Tool Gateway: it routes an Intent to a registered Skill
// and returns a result. The Gateway is the only place that produces side effects.
//
// Phase 0 ships a single Skill: http.fetch. Phase 1 adds the Skill Registry
// with install/version/health surfaces.
package skill

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"orbit-runtime/internal/intent"
)

type SideEffectLevel string

const (
	SideRead        SideEffectLevel = "read"
	SideWrite       SideEffectLevel = "write"
	SideExternal    SideEffectLevel = "external"
	SideDestructive SideEffectLevel = "destructive"
)

type Result struct {
	CallID string
	Output json.RawMessage
}

type Skill interface {
	Name() string
	SideEffectLevel() SideEffectLevel
	Invoke(ctx context.Context, input json.RawMessage) (json.RawMessage, error)
}

type Gateway struct {
	registry map[string]Skill
}

func NewGateway() *Gateway { return &Gateway{registry: map[string]Skill{}} }

func (g *Gateway) Register(s Skill) { g.registry[s.Name()] = s }

func (g *Gateway) Invoke(ctx context.Context, in *intent.Intent) (*Result, error) {
	tool := in.TargetTool()
	s, ok := g.registry[tool]
	if !ok {
		return nil, fmt.Errorf("skill: tool %q not registered", tool)
	}
	// For tool_invocation, the actual input is in target.input.
	var input struct {
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(in.Target, &input); err != nil {
		return nil, fmt.Errorf("skill: bad target shape: %w", err)
	}
	out, err := s.Invoke(ctx, input.Input)
	if err != nil {
		return nil, err
	}
	return &Result{CallID: newCallID(), Output: out}, nil
}

// --- http.fetch skill (Phase 0) ---

type HTTPFetchSkill struct {
	client  *http.Client
	maxBody int64
}

func NewHTTPFetchSkill() *HTTPFetchSkill {
	return &HTTPFetchSkill{
		client:  &http.Client{Timeout: 10 * time.Second},
		maxBody: 1 << 20, // 1 MiB cap for Phase 0
	}
}

func (s *HTTPFetchSkill) Name() string                     { return "http.fetch" }
func (s *HTTPFetchSkill) SideEffectLevel() SideEffectLevel { return SideExternal }

type httpFetchInput struct {
	URL     string            `json:"url"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

type httpFetchOutput struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

func (s *HTTPFetchSkill) Invoke(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var input httpFetchInput
	if err := json.Unmarshal(in, &input); err != nil {
		return nil, fmt.Errorf("http.fetch: bad input: %w", err)
	}
	method := input.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, input.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("http.fetch: build request: %w", err)
	}
	for k, v := range input.Headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http.fetch: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, s.maxBody))
	if err != nil {
		return nil, fmt.Errorf("http.fetch: read body: %w", err)
	}
	headers := map[string]string{}
	for k, vs := range resp.Header {
		if len(vs) > 0 {
			headers[k] = vs[0]
		}
	}
	out := httpFetchOutput{
		Status:  resp.StatusCode,
		Headers: headers,
		Body:    string(body),
	}
	return json.Marshal(out)
}

func newCallID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "tc_" + hex.EncodeToString(b[:])
}
