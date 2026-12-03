package enterprise

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const PinnedDSHVersion = "0.1.0-rc.8+141eb6f"

var ErrRuntimeUnavailable = errors.New("DSH runtime is not configured")

type RuntimeCredential struct {
	APIKey  string
	BaseURL string
	Model   string
}

type CredentialResolver func(tenantID, provider string) (RuntimeCredential, error)

type RuntimeConfig struct {
	Command           string
	ConfigPath        string
	Provider          string
	Model             string
	DataRoot          string
	BrokerURL         string
	BrokerToken       string
	ResolveCredential CredentialResolver
	StartupLimit      time.Duration
}

type Runtime interface {
	Status(tenantID, workspaceID string) RuntimeStatus
	Prompt(context.Context, string, string, string, string, func(SessionEvent) error) (string, int, error)
	ReloadTenant(context.Context, string) error
	Close(context.Context) error
}

// RuntimePool owns one long-lived DSH process per tenant workspace. This is a
// process isolation boundary: a runtime never serves sessions from two tenants.
// A process can serve many sessions for its one tenant workspace.
type RuntimePool struct {
	ctx        context.Context
	cancel     context.CancelFunc
	config     RuntimeConfig
	command    string
	configPath string
	mu         sync.Mutex
	processes  map[string]*runtimeProcess
	generation map[string]int
	configErr  string
}

func NewRuntimePool(parent context.Context, config RuntimeConfig) *RuntimePool {
	ctx, cancel := context.WithCancel(parent)
	if config.StartupLimit <= 0 {
		config.StartupLimit = 30 * time.Second
	}
	pool := &RuntimePool{
		ctx: ctx, cancel: cancel, config: config, processes: map[string]*runtimeProcess{}, generation: map[string]int{},
	}
	command := strings.TrimSpace(config.Command)
	if command == "" {
		pool.configErr = "DSH_RUNTIME_COMMAND is not set"
		return pool
	}
	resolved, err := exec.LookPath(command)
	if err != nil {
		pool.configErr = fmt.Sprintf("runtime command %q was not found", command)
		return pool
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		pool.configErr = "resolve DSH runtime command: " + err.Error()
		return pool
	}
	configPath, err := filepath.Abs(config.ConfigPath)
	if err != nil {
		pool.configErr = "resolve DSH config: " + err.Error()
		return pool
	}
	if _, err := os.Stat(configPath); err != nil {
		pool.configErr = "DSH config is unavailable: " + err.Error()
		return pool
	}
	pool.command, pool.configPath = resolved, configPath
	return pool
}

func (p *RuntimePool) Status(tenantID, workspaceID string) RuntimeStatus {
	status := RuntimeStatus{
		State: RuntimeStopped, TenantID: tenantID, WorkspaceID: workspaceID,
		Provider: p.config.Provider, Model: p.config.Model, PinnedDSH: PinnedDSHVersion,
	}
	if p.configErr != "" {
		status.State, status.LastError = RuntimeUnconfigured, p.configErr
		return status
	}
	credential, err := p.resolveCredential(tenantID)
	if err != nil {
		status.State, status.LastError = RuntimeUnconfigured, err.Error()
		return status
	}
	status.Model = credential.Model
	key := runtimeKey(tenantID, workspaceID)
	p.mu.Lock()
	process := p.processes[key]
	status.Generation = p.generation[key]
	p.mu.Unlock()
	if process == nil {
		return status
	}
	return process.status(tenantID, workspaceID, p.config.Provider, credential.Model)
}

func (p *RuntimePool) Prompt(
	ctx context.Context,
	tenantID, workspaceID, sessionID, content string,
	sink func(SessionEvent) error,
) (string, int, error) {
	if !safeID(tenantID) || !safeID(workspaceID) || !safeID(sessionID) {
		return "", 0, errors.New("invalid tenant, workspace, or session id")
	}
	if strings.TrimSpace(content) == "" {
		return "", 0, errors.New("message content is required")
	}
	process, err := p.process(tenantID, workspaceID)
	if err != nil {
		return "", 0, err
	}
	response, err := process.prompt(ctx, sessionID, content, sink)
	return response, process.generation, err
}

func (p *RuntimePool) process(tenantID, workspaceID string) (*runtimeProcess, error) {
	if p.configErr != "" {
		return nil, fmt.Errorf("%w: %s", ErrRuntimeUnavailable, p.configErr)
	}
	key := runtimeKey(tenantID, workspaceID)
	p.mu.Lock()
	defer p.mu.Unlock()
	if current := p.processes[key]; current != nil && current.alive() {
		return current, nil
	}
	p.generation[key]++
	generation := p.generation[key]
	credential, err := p.resolveCredential(tenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRuntimeUnavailable, err)
	}

	process, err := p.startProcess(tenantID, workspaceID, generation, credential)
	if err != nil {
		return nil, err
	}
	p.processes[key] = process
	return process, nil
}

func (p *RuntimePool) startProcess(tenantID, workspaceID string, generation int, credential RuntimeCredential) (*runtimeProcess, error) {
	workspace := filepath.Join(p.config.DataRoot, "workspaces", tenantID, workspaceID)
	sessionRoot := filepath.Join(p.config.DataRoot, "dsh-sessions", tenantID, workspaceID)
	if err := os.MkdirAll(workspace, 0o750); err != nil {
		return nil, fmt.Errorf("create tenant workspace: %w", err)
	}
	if err := os.MkdirAll(sessionRoot, 0o750); err != nil {
		return nil, fmt.Errorf("create tenant session root: %w", err)
	}

	cmd := exec.CommandContext(p.ctx, p.command, p.configPath)
	cmd.Dir = workspace
	cmd.Env = runtimeEnv(p.config, credential, tenantID, workspaceID, workspace, sessionRoot)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	runtime := newRuntimeProcess(cmd, stdin, stdout, stderr, generation)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start DSH runtime: %w", err)
	}
	runtime.startedAt = time.Now().UTC()
	runtime.startReaders()

	ctx, cancel := context.WithTimeout(p.ctx, p.config.StartupLimit)
	defer cancel()
	var result struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := runtime.request(ctx, "initialize", map[string]any{
		"cwd": workspace, "provider": p.config.Provider, "model": credential.Model,
	}, &result); err != nil {
		_ = runtime.close(context.Background())
		return nil, fmt.Errorf("initialize DSH runtime: %w", err)
	}
	if result.ServerInfo.Name != "deepseek-harness-sdk-runtime" {
		_ = runtime.close(context.Background())
		return nil, fmt.Errorf("unexpected DSH runtime identity %q", result.ServerInfo.Name)
	}
	runtime.markReady()
	return runtime, nil
}

func (p *RuntimePool) resolveCredential(tenantID string) (RuntimeCredential, error) {
	if p.config.ResolveCredential == nil {
		return RuntimeCredential{}, errors.New("model credential resolver is not configured")
	}
	credential, err := p.config.ResolveCredential(tenantID, p.config.Provider)
	if err != nil {
		return RuntimeCredential{}, err
	}
	if strings.TrimSpace(credential.APIKey) == "" || strings.TrimSpace(credential.BaseURL) == "" || strings.TrimSpace(credential.Model) == "" {
		return RuntimeCredential{}, errors.New("model credential is incomplete")
	}
	return credential, nil
}

// ReloadTenant revokes every live model process for one tenant. The next
// prompt starts a new generation and resolves the latest credential version.
func (p *RuntimePool) ReloadTenant(ctx context.Context, tenantID string) error {
	if !safeID(tenantID) {
		return errors.New("invalid tenant id")
	}
	p.mu.Lock()
	processes := make([]*runtimeProcess, 0)
	for key, process := range p.processes {
		if strings.HasPrefix(key, tenantID+"/") {
			processes = append(processes, process)
			delete(p.processes, key)
		}
	}
	p.mu.Unlock()
	var errs []error
	for _, process := range processes {
		if err := process.close(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (p *RuntimePool) Close(ctx context.Context) error {
	p.cancel()
	p.mu.Lock()
	processes := make([]*runtimeProcess, 0, len(p.processes))
	for _, process := range p.processes {
		processes = append(processes, process)
	}
	p.processes = map[string]*runtimeProcess{}
	p.mu.Unlock()
	var errs []error
	for _, process := range processes {
		if err := process.close(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func runtimeEnv(config RuntimeConfig, credential RuntimeCredential, tenantID, workspaceID, workspace, sessionRoot string) []string {
	// Start from an allowlist. The API server may hold database, cloud, signing,
	// or unrelated tenant credentials that a model runtime must never inherit.
	env := make([]string, 0, 12)
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "TZ"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	env = setEnv(env, "DSH_CWD", workspace)
	env = setEnv(env, "DSH_SESSION_ROOT", sessionRoot)
	env = setEnv(env, "DSH_MODEL", credential.Model)
	env = setEnv(env, "ORBIT_TENANT_ID", tenantID)
	env = setEnv(env, "ORBIT_WORKSPACE_ID", workspaceID)
	if strings.TrimSpace(config.BrokerURL) != "" {
		env = setEnv(env, "ORBIT_BROKER_URL", strings.TrimRight(config.BrokerURL, "/"))
		env = setEnv(env, "ORBIT_BROKER_TOKEN", config.BrokerToken)
	}
	if value := os.Getenv("DSH_SYSTEM_PROMPT"); value != "" {
		env = setEnv(env, "DSH_SYSTEM_PROMPT", value)
	}
	switch config.Provider {
	case "qwen":
		env = setEnv(env, "QWEN_API_KEY", credential.APIKey)
		env = setEnv(env, "QWEN_BASE_URL", credential.BaseURL)
	case "deepseek-official":
		env = setEnv(env, "DEEPSEEK_API_KEY", credential.APIKey)
		env = setEnv(env, "DEEPSEEK_BASE_URL", credential.BaseURL)
	}
	return env
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i := range env {
		if strings.HasPrefix(env[i], prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func runtimeKey(tenantID, workspaceID string) string { return tenantID + "/" + workspaceID }

type rpcResponse struct {
	Result json.RawMessage
	Error  *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

type rpcNotification struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type runtimeProcess struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     io.Reader
	stderr     io.Reader
	generation int
	startedAt  time.Time

	writeMu    sync.Mutex
	mu         sync.Mutex
	nextID     int64
	pending    map[int64]chan rpcResponse
	notifs     chan rpcNotification
	done       chan struct{}
	ready      bool
	dead       bool
	lastErr    string
	stderrTail string
	promptMu   sync.Mutex
}

func newRuntimeProcess(cmd *exec.Cmd, stdin io.WriteCloser, stdout, stderr io.Reader, generation int) *runtimeProcess {
	return &runtimeProcess{
		cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr, generation: generation,
		pending: map[int64]chan rpcResponse{}, notifs: make(chan rpcNotification, 1024), done: make(chan struct{}),
	}
}

func (p *runtimeProcess) startReaders() {
	go p.readStdout()
	go p.readStderr()
	go func() {
		err := p.cmd.Wait()
		p.mu.Lock()
		p.dead = true
		if err != nil {
			p.lastErr = err.Error()
		}
		pending := p.pending
		p.pending = map[int64]chan rpcResponse{}
		p.mu.Unlock()
		for _, ch := range pending {
			close(ch)
		}
		close(p.done)
	}()
}

func (p *runtimeProcess) readStdout() {
	scanner := bufio.NewScanner(p.stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		var envelope struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int             `json:"code"`
				Message string          `json:"message"`
				Data    json.RawMessage `json:"data"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			p.setError("invalid JSON-RPC output: " + err.Error())
			continue
		}
		if envelope.Method != "" {
			select {
			case p.notifs <- rpcNotification{Method: envelope.Method, Params: envelope.Params}:
			case <-p.done:
			}
			continue
		}
		var id int64
		if err := json.Unmarshal(envelope.ID, &id); err != nil {
			continue
		}
		p.mu.Lock()
		ch := p.pending[id]
		delete(p.pending, id)
		p.mu.Unlock()
		if ch != nil {
			ch <- rpcResponse{Result: envelope.Result, Error: envelope.Error}
			close(ch)
		}
	}
	if err := scanner.Err(); err != nil {
		p.setError("read DSH stdout: " + err.Error())
	}
}

func (p *runtimeProcess) readStderr() {
	scanner := bufio.NewScanner(p.stderr)
	scanner.Buffer(make([]byte, 16*1024), 256*1024)
	for scanner.Scan() {
		p.mu.Lock()
		p.stderrTail = limitTail(p.stderrTail+scanner.Text()+"\n", 8192)
		p.mu.Unlock()
	}
}

func (p *runtimeProcess) request(ctx context.Context, method string, params any, target any) error {
	p.mu.Lock()
	if p.dead {
		err := p.runtimeErrorLocked()
		p.mu.Unlock()
		return err
	}
	p.nextID++
	id := p.nextID
	response := make(chan rpcResponse, 1)
	p.pending[id] = response
	p.mu.Unlock()

	frame, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	_, err = p.stdin.Write(append(frame, '\n'))
	p.writeMu.Unlock()
	if err != nil {
		return err
	}

	select {
	case result, ok := <-response:
		if !ok {
			p.mu.Lock()
			err := p.runtimeErrorLocked()
			p.mu.Unlock()
			return err
		}
		if result.Error != nil {
			return fmt.Errorf("JSON-RPC %s failed (%d): %s", method, result.Error.Code, result.Error.Message)
		}
		if target == nil || len(result.Result) == 0 {
			return nil
		}
		return json.Unmarshal(result.Result, target)
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return ctx.Err()
	case <-p.done:
		p.mu.Lock()
		err := p.runtimeErrorLocked()
		p.mu.Unlock()
		return err
	}
}

func (p *runtimeProcess) prompt(ctx context.Context, sessionID, content string, sink func(SessionEvent) error) (string, error) {
	p.promptMu.Lock()
	defer p.promptMu.Unlock()
	for {
		select {
		case <-p.notifs:
			continue
		default:
		}
		break
	}
	var accepted struct {
		MessageID string `json:"messageId"`
	}
	if err := p.request(ctx, "session/prompt", map[string]any{
		"sessionId":     sessionID,
		"contentBlocks": []map[string]string{{"type": "text", "text": content}},
	}, &accepted); err != nil {
		return "", err
	}
	if accepted.MessageID == "" {
		return "", errors.New("DSH accepted a prompt without a message id")
	}
	received := false
	finalResponse := ""
	var turnErr error
	for {
		select {
		case notification := <-p.notifs:
			switch notification.Method {
			case "session.event":
				var params struct {
					SessionID string `json:"sessionId"`
					Event     struct {
						Seq  int64           `json:"seq"`
						Type string          `json:"type"`
						Data json.RawMessage `json:"data"`
					} `json:"event"`
				}
				if json.Unmarshal(notification.Params, &params) != nil || params.SessionID != sessionID {
					continue
				}
				if params.Event.Type == "agent/inbox/spliced" && containsMessageID(params.Event.Data, accepted.MessageID) {
					received = true
				}
				if params.Event.Type == "assistant/message" {
					if text := assistantText(params.Event.Data); text != "" {
						finalResponse = text
					}
				}
				if params.Event.Type == "turn/end" {
					turnErr = turnFailure(params.Event.Data)
				}
				if sink != nil {
					if err := sink(SessionEvent{RuntimeSeq: params.Event.Seq, Type: params.Event.Type, Data: params.Event.Data}); err != nil {
						return "", err
					}
				}
			case "session.status":
				var params struct {
					SessionID string `json:"sessionId"`
					Status    string `json:"status"`
				}
				if json.Unmarshal(notification.Params, &params) == nil && params.SessionID == sessionID && received && params.Status == "idle" {
					if turnErr != nil {
						return "", turnErr
					}
					return finalResponse, nil
				}
			}
		case <-ctx.Done():
			return "", ctx.Err()
		case <-p.done:
			p.mu.Lock()
			err := p.runtimeErrorLocked()
			p.mu.Unlock()
			return "", err
		}
	}
}

func (p *runtimeProcess) close(ctx context.Context) error {
	if p.alive() {
		shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
		_ = p.request(shutdownCtx, "shutdown", map[string]any{}, nil)
		cancel()
		_ = p.stdin.Close()
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		return ctx.Err()
	case <-time.After(3 * time.Second):
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		return errors.New("timed out stopping DSH runtime")
	}
}

func (p *runtimeProcess) alive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.dead
}

func (p *runtimeProcess) markReady() {
	p.mu.Lock()
	p.ready = true
	p.mu.Unlock()
}

func (p *runtimeProcess) setError(message string) {
	p.mu.Lock()
	p.lastErr = message
	p.mu.Unlock()
}

func (p *runtimeProcess) status(tenantID, workspaceID, provider, model string) RuntimeStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := RuntimeStarting
	if p.dead {
		state = RuntimeDegraded
	} else if p.ready {
		state = RuntimeReady
	}
	started := p.startedAt
	lastError := p.lastErr
	if lastError == "" && p.dead {
		lastError = strings.TrimSpace(p.stderrTail)
	}
	pid := 0
	if p.cmd.Process != nil {
		pid = p.cmd.Process.Pid
	}
	return RuntimeStatus{
		State: state, TenantID: tenantID, WorkspaceID: workspaceID, Provider: provider, Model: model,
		PID: pid, Generation: p.generation, StartedAt: &started, LastError: lastError, PinnedDSH: PinnedDSHVersion,
	}
}

func (p *runtimeProcess) runtimeErrorLocked() error {
	message := p.lastErr
	if tail := strings.TrimSpace(p.stderrTail); tail != "" {
		message += ": " + tail
	}
	message = strings.Trim(message, ": ")
	if message == "" {
		message = "DSH runtime exited"
	}
	return errors.New(message)
}

func containsMessageID(data json.RawMessage, messageID string) bool {
	var payload struct {
		Inserted []struct {
			ID string `json:"id"`
		} `json:"inserted"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return false
	}
	for _, message := range payload.Inserted {
		if message.ID == messageID {
			return true
		}
	}
	return false
}

func assistantText(data json.RawMessage) string {
	var payload struct {
		Message struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return ""
	}
	var out strings.Builder
	for _, block := range payload.Message.Content {
		if block.Type == "text" {
			out.WriteString(block.Text)
		}
	}
	return out.String()
}

func turnFailure(data json.RawMessage) error {
	var payload struct {
		Reason struct {
			Kind  string `json:"kind"`
			Error struct {
				Message string `json:"message"`
				Code    string `json:"code"`
				Status  int    `json:"status"`
			} `json:"error"`
		} `json:"reason"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Reason.Kind != "error" {
		return nil
	}
	message := strings.TrimSpace(payload.Reason.Error.Message)
	if message == "" {
		message = "DSH model turn failed"
	}
	details := make([]string, 0, 2)
	if payload.Reason.Error.Code != "" {
		details = append(details, payload.Reason.Error.Code)
	}
	if payload.Reason.Error.Status != 0 {
		details = append(details, fmt.Sprintf("HTTP %d", payload.Reason.Error.Status))
	}
	if len(details) > 0 {
		message += " (" + strings.Join(details, ", ") + ")"
	}
	return errors.New(message)
}

func limitTail(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[len(value)-max:]
}
