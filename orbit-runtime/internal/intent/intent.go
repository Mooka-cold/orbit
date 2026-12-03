// Package intent validates the Intent DSL — the API contract between LLM and runtime.
// LLM must produce a JSON object that strictly conforms to the embedded schema.
// Any schema violation = the entire run is rejected before any side effect.
package intent

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

//go:embed schema.json
var schemaBytes []byte

var compiled *jsonschema.Schema

func init() {
	c := jsonschema.NewCompiler()
	if err := c.AddResource("https://orbit.runtime/schemas/intent/v1.json",
		bytesReader(schemaBytes)); err != nil {
		panic(fmt.Sprintf("intent: load schema: %v", err))
	}
	s, err := c.Compile("https://orbit.runtime/schemas/intent/v1.json")
	if err != nil {
		panic(fmt.Sprintf("intent: compile schema: %v", err))
	}
	compiled = s
}

// Intent is the typed shape after JSON Schema validation.
// The Target field stays as RawMessage because it's polymorphic (oneOf).
type Intent struct {
	IntentID    string          `json:"intent_id"`
	Kind        string          `json:"kind"`
	Actor       Actor           `json:"actor"`
	Target      json.RawMessage `json:"target"`
	Context     Context         `json:"context"`
	Constraints Constraints     `json:"constraints"`
	Explain     *Explain        `json:"explain,omitempty"`
}

type Actor struct {
	AgentID      string  `json:"agent_id"`
	AgentVersion string  `json:"agent_version"`
	HumanProxyID *string `json:"human_proxy_id,omitempty"`
}

type Context struct {
	RunID        string  `json:"run_id"`
	WorkspaceID  string  `json:"workspace_id"`
	TenantID     string  `json:"tenant_id"`
	TraceID      string  `json:"trace_id,omitempty"`
	ParentSpanID *string `json:"parent_span_id,omitempty"`
}

type Constraints struct {
	ReadOnly                     *bool    `json:"read_only,omitempty"`
	MaxRows                      *int     `json:"max_rows,omitempty"`
	FieldWhitelist               []string `json:"field_whitelist,omitempty"`
	CredentialTTLS               *int     `json:"credential_ttl_s,omitempty"`
	MaxCalls                     *int     `json:"max_calls,omitempty"`
	NonTransferable              *bool    `json:"non_transferable,omitempty"`
	RequiresApprovalAboveCostUSD *float64 `json:"requires_approval_above_cost_usd,omitempty"`
}

type Explain struct {
	Rationale    string   `json:"rationale,omitempty"`
	Alternatives []string `json:"alternatives,omitempty"`
	Confidence   *float64 `json:"confidence,omitempty"`
}

// Validate parses bytes, validates against the schema, and returns a typed Intent.
// Returns a *ValidationError if the input fails schema validation.
func Validate(b []byte) (*Intent, error) {
	var raw any
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("intent: invalid json: %w", err)
	}
	if err := compiled.Validate(raw); err != nil {
		return nil, &ValidationError{Err: err}
	}
	var in Intent
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("intent: re-marshal: %w", err)
	}
	return &in, nil
}

// ValidationError wraps a schema validation failure with human-readable detail.
type ValidationError struct{ Err error }

func (e *ValidationError) Error() string {
	var ve *jsonschema.ValidationError
	if errors.As(e.Err, &ve) {
		// Use the library's built-in formatter (walks the causes for full detail).
		return "intent: " + ve.Error()
	}
	return "intent: schema violation: " + e.Err.Error()
}

func (e *ValidationError) Unwrap() error { return e.Err }

// ReadOnly returns the read_only flag with a default of false.
func (i *Intent) ReadOnly() bool {
	if i.Constraints.ReadOnly == nil {
		return false
	}
	return *i.Constraints.ReadOnly
}

// MaxCalls returns max_calls with a default of 1.
func (i *Intent) MaxCalls() int {
	if i.Constraints.MaxCalls == nil {
		return 1
	}
	return *i.Constraints.MaxCalls
}

// TargetTool returns the tool name for tool_invocation intents, "" otherwise.
func (i *Intent) TargetTool() string {
	if i.Kind != "tool_invocation" {
		return ""
	}
	var t struct {
		Tool string `json:"tool"`
	}
	_ = json.Unmarshal(i.Target, &t)
	return t.Tool
}

// bytesReader is a tiny io.Reader wrapper to avoid importing io just for embed.
type bytesReaderT struct {
	b []byte
	i int
}

func bytesReader(b []byte) *bytesReaderT { return &bytesReaderT{b: b} }

func (r *bytesReaderT) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, errEOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

var errEOF = errors.New("EOF")
