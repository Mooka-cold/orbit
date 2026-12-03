package enterprise

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"orbit-runtime/internal/credential"
)

type CredentialTestResult struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Endpoint  string `json:"endpoint"`
	LatencyMS int64  `json:"latency_ms"`
	Status    string `json:"status"`
}

// Controller coordinates tenant-scoped durable state with the replaceable DSH
// runtime plane. Runtime failures are recorded on the Session before returning.
type Controller struct {
	store        Repository
	runtime      Runtime
	credentials  *credential.Store
	provider     string
	defaultModel string
}

func NewController(store Repository, runtime Runtime, defaultModel string) *Controller {
	return &Controller{store: store, runtime: runtime, defaultModel: defaultModel}
}

func NewControllerWithCredentials(store Repository, runtime Runtime, credentials *credential.Store, provider, defaultModel string) *Controller {
	return &Controller{store: store, runtime: runtime, credentials: credentials, provider: provider, defaultModel: defaultModel}
}

func (c *Controller) ListTenants() ([]*Tenant, error) { return c.store.ListTenants() }
func (c *Controller) CreateTenant(req CreateTenantRequest) (*Tenant, error) {
	return c.store.CreateTenant(req)
}
func (c *Controller) Tenant(id string) (*Tenant, error) { return c.store.Tenant(id) }

func (c *Controller) CreateSession(tenantID string, req CreateSessionRequest) (*Session, error) {
	if strings.TrimSpace(req.Model) == "" && c.credentials != nil && c.provider != "" {
		if secret, err := c.credentials.Resolve(tenantID, c.provider); err == nil {
			req.Model = secret.Model
		}
	}
	return c.store.CreateSession(tenantID, req, c.defaultModel)
}
func (c *Controller) ListSessions(tenantID string) ([]*Session, error) {
	return c.store.ListSessions(tenantID)
}
func (c *Controller) Session(tenantID, sessionID string) (*Session, error) {
	return c.store.Session(tenantID, sessionID)
}

func (c *Controller) RuntimeStatus(tenantID, workspaceID string) RuntimeStatus {
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = "workspace_default"
	}
	return c.runtime.Status(tenantID, workspaceID)
}

func (c *Controller) ListCredentials(tenantID string) ([]credential.Metadata, error) {
	if c.credentials == nil {
		return nil, errors.New("credential manager is not configured")
	}
	if _, err := c.store.Tenant(tenantID); err != nil {
		return nil, err
	}
	return c.credentials.List(tenantID)
}

func (c *Controller) UpsertCredential(ctx context.Context, tenantID, provider string, req credential.UpsertRequest) (*credential.Metadata, error) {
	if c.credentials == nil {
		return nil, errors.New("credential manager is not configured")
	}
	if _, err := c.store.Tenant(tenantID); err != nil {
		return nil, err
	}
	req.Provider = provider
	metadata, err := c.credentials.Upsert(tenantID, req)
	if err != nil {
		return nil, err
	}
	reloadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.runtime.ReloadTenant(reloadCtx, tenantID); err != nil {
		return metadata, fmt.Errorf("credential was stored but tenant runtime reload failed: %w", err)
	}
	return metadata, nil
}

func (c *Controller) DeleteCredential(ctx context.Context, tenantID, provider string) error {
	if c.credentials == nil {
		return errors.New("credential manager is not configured")
	}
	if _, err := c.store.Tenant(tenantID); err != nil {
		return err
	}
	if err := c.credentials.Delete(tenantID, provider); err != nil {
		return err
	}
	reloadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.runtime.ReloadTenant(reloadCtx, tenantID)
}

func (c *Controller) TestCredential(ctx context.Context, tenantID, provider string) (*CredentialTestResult, error) {
	if c.credentials == nil {
		return nil, errors.New("credential manager is not configured")
	}
	secret, err := c.credentials.Resolve(tenantID, provider)
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(strings.TrimRight(secret.BaseURL, "/") + "/models")
	if err != nil || endpoint.Hostname() == "" || endpoint.Scheme != "https" {
		return nil, errors.New("model endpoint must be an absolute HTTPS URL")
	}
	ips, err := net.LookupIP(endpoint.Hostname())
	if err != nil {
		return nil, fmt.Errorf("resolve model endpoint: %w", err)
	}
	for _, ip := range ips {
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return nil, errors.New("private model endpoints require an explicit deployment allowlist")
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+secret.APIKey)
	started := time.Now()
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return nil, fmt.Errorf("connect model endpoint: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("model endpoint returned HTTP %d", response.StatusCode)
	}
	return &CredentialTestResult{Provider: provider, Model: secret.Model, Endpoint: secret.BaseURL, LatencyMS: time.Since(started).Milliseconds(), Status: "connected"}, nil
}

func (c *Controller) Prompt(ctx context.Context, tenantID, sessionID string, req PromptRequest) (*PromptResult, error) {
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return nil, errors.New("message content is required")
	}
	session, err := c.store.Session(tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	_, err = c.store.UpdateSession(tenantID, sessionID, func(current *Session) error {
		if current.State == SessionRunning || current.State == SessionStarting {
			return errors.New("session already has an active turn")
		}
		current.State, current.Error = SessionStarting, ""
		return nil
	})
	if err != nil {
		return nil, err
	}

	response, generation, runErr := c.runtime.Prompt(
		ctx, tenantID, session.WorkspaceID, sessionID, content,
		func(event SessionEvent) error {
			// DSH's own tenant-scoped JSONL remains the raw token-stream journal.
			// Orbit stores the durable surface and lifecycle projection; persisting
			// every token delta would turn one short answer into dozens of atomic
			// control-plane writes and unbounded API payload growth.
			if event.Type == "assistant/chunk" {
				return nil
			}
			return c.store.AppendEvent(tenantID, sessionID, event)
		},
	)
	_, updateErr := c.store.UpdateSession(tenantID, sessionID, func(current *Session) error {
		current.RuntimeGeneration = generation
		if c.credentials != nil && c.provider != "" {
			if secret, err := c.credentials.Resolve(tenantID, c.provider); err == nil {
				current.Model = secret.Model
			}
		}
		if runErr != nil {
			current.State = SessionFailed
			if errors.Is(runErr, ErrRuntimeUnavailable) {
				current.State = SessionUnavailable
			}
			current.Error = runErr.Error()
			return nil
		}
		current.State, current.Error, current.LastResponse = SessionIdle, "", response
		return nil
	})
	if runErr != nil {
		return nil, runErr
	}
	if updateErr != nil {
		return nil, updateErr
	}
	return &PromptResult{SessionID: sessionID, Response: response, State: string(SessionIdle)}, nil
}

func (c *Controller) Close(ctx context.Context) error { return c.runtime.Close(ctx) }
