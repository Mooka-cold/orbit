// Package codexapp adapts the Codex App Server JSON-RPC protocol to Orbit's
// engine-neutral execution contract. Orbit remains the durable control plane;
// Codex owns only the live coding turn and its resumable thread.
package codexapp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const Engine = "codex"

type Config struct {
	Command       string
	DataRoot      string
	WorkspaceRoot string
	// CodexHome reuses an existing Codex installation and its login session.
	// It is intended for the single-user local Runner; multi-tenant workers
	// should leave it empty and provide ResolveAPIKey instead.
	CodexHome     string
	Model         string
	DiscoverModel bool
	Timeout       time.Duration
	ResolveAPIKey func(tenantID string) (string, error)
}

type Status struct {
	State         string `json:"state"`
	Engine        string `json:"engine"`
	Model         string `json:"model,omitempty"`
	Command       string `json:"command,omitempty"`
	WorkspaceRoot string `json:"workspace_root,omitempty"`
	ExecutionHost string `json:"execution_host,omitempty"`
	AuthMode      string `json:"auth_mode,omitempty"`
	LastError     string `json:"last_error,omitempty"`
}

type Event struct {
	Seq    int64           `json:"seq"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type ExecuteRequest struct {
	TenantID     string          `json:"tenant_id"`
	RunID        string          `json:"run_id"`
	ThreadID     string          `json:"thread_id,omitempty"`
	WorkspaceID  string          `json:"workspace_id"`
	AgentID      string          `json:"agent_id"`
	StepID       string          `json:"step_id,omitempty"`
	Role         string          `json:"role,omitempty"`
	ReadOnly     bool            `json:"read_only,omitempty"`
	Objective    string          `json:"objective"`
	Instructions string          `json:"instructions"`
	Context      json.RawMessage `json:"context"`
}

type ExecuteResult struct {
	ThreadID     string          `json:"thread_id"`
	Response     string          `json:"response"`
	Events       []Event         `json:"events"`
	RawTrace     json.RawMessage `json:"raw_trace,omitempty"`
	Patch        string          `json:"patch,omitempty"`
	ChangedFiles []string        `json:"changed_files,omitempty"`
	Evidence     json.RawMessage `json:"evidence,omitempty"`
}

type CommandEvidence struct {
	Command  string `json:"command"`
	Output   string `json:"output"`
	ExitCode *int   `json:"exit_code"`
	Status   string `json:"status"`
}

type ExecutionEvidence struct {
	VerificationPath string            `json:"verification_workspace,omitempty"`
	Model            string            `json:"model,omitempty"`
	WorkspaceID      string            `json:"workspace_id"`
	WorkspacePath    string            `json:"workspace_path"`
	BaseCommit       string            `json:"base_commit"`
	HeadCommit       string            `json:"head_commit"`
	Branch           string            `json:"branch"`
	PatchSHA256      string            `json:"patch_sha256"`
	Commands         []CommandEvidence `json:"commands"`
	TurnStatus       string            `json:"turn_status"`
	Role             string            `json:"role"`
	StepID           string            `json:"step_id"`
	CollectionError  string            `json:"collection_error,omitempty"`
}

type Runtime interface {
	Status() Status
	Execute(context.Context, ExecuteRequest) (*ExecuteResult, error)
}

type AppServer struct {
	config  Config
	command string
	err     string
}

func New(config Config) *AppServer {
	if config.Timeout <= 0 {
		config.Timeout = 30 * time.Minute
	}
	r := &AppServer{config: config}
	command := strings.TrimSpace(config.Command)
	if command == "" {
		r.err = "CODEX_COMMAND is not configured"
		return r
	}
	resolved, err := exec.LookPath(command)
	if err != nil {
		r.err = fmt.Sprintf("Codex command %q was not found", command)
		return r
	}
	r.command = resolved
	if strings.TrimSpace(config.WorkspaceRoot) == "" {
		r.err = "Codex workspace root is not configured"
		return r
	}
	abs, err := filepath.Abs(config.WorkspaceRoot)
	if err != nil {
		r.err = "resolve Codex workspace root: " + err.Error()
		return r
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		r.err = "Codex workspace root is unavailable"
		return r
	}
	r.config.WorkspaceRoot = abs
	return r
}

func (r *AppServer) Status() Status {
	authMode := "tenant_api_key"
	executionHost := "worker"
	if strings.TrimSpace(r.config.CodexHome) != "" {
		authMode = "local_codex_login"
		executionHost = "local_mac"
	}
	status := Status{State: "ready", Engine: Engine, Model: r.config.Model, Command: r.command, WorkspaceRoot: r.config.WorkspaceRoot, ExecutionHost: executionHost, AuthMode: authMode}
	if r.err != "" {
		status.State, status.LastError = "unconfigured", r.err
	}
	return status
}

func (r *AppServer) Execute(parent context.Context, input ExecuteRequest) (result *ExecuteResult, resultErr error) {
	if r.err != "" {
		return nil, errors.New(r.err)
	}
	if !safeID(input.TenantID) || !safeID(input.RunID) || !safeID(input.WorkspaceID) {
		return nil, errors.New("invalid tenant, run, or workspace id")
	}
	if input.StepID != "" && !safeID(input.StepID) {
		return nil, errors.New("invalid Codex step id")
	}
	unlock, err := r.lockWorkspace(input.TenantID, input.RunID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	workspace, err := r.workspace(input.TenantID, input.RunID)
	if err != nil {
		return nil, err
	}
	baseCommit, err := r.baseCommit(input.TenantID, input.RunID, workspace)
	if err != nil {
		return nil, err
	}
	proof := ExecutionEvidence{WorkspaceID: input.WorkspaceID, WorkspacePath: workspace, BaseCommit: baseCommit, Commands: []CommandEvidence{}, TurnStatus: "failed", Role: input.Role, StepID: input.StepID}
	partial := &ExecuteResult{ThreadID: strings.TrimSpace(input.ThreadID), Events: []Event{}}
	trace := &traceCollector{}
	// A cancelled turn can still have changed files. Collect from a fresh bounded
	// context after the child process cleanup, never from the cancelled caller.
	defer func() {
		partial.Events = trace.compact
		partial.RawTrace = trace.archive()
		evidenceCtx, evidenceCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer evidenceCancel()
		var collectErr error
		partial.Patch, partial.ChangedFiles, collectErr = collectChangesFromBase(evidenceCtx, workspace, baseCommit)
		if collectErr != nil {
			proof.CollectionError = collectErr.Error()
			resultErr = errors.Join(resultErr, fmt.Errorf("collect Codex execution evidence: %w", collectErr))
		}
		proof.HeadCommit = gitValue(evidenceCtx, workspace, "rev-parse", "HEAD")
		proof.Branch = gitValue(evidenceCtx, workspace, "branch", "--show-current")
		proof.PatchSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(partial.Patch)))
		if errors.Is(resultErr, context.Canceled) || errors.Is(resultErr, context.DeadlineExceeded) {
			proof.TurnStatus = "interrupted"
		}
		partial.Evidence, _ = json.Marshal(proof)
		result = partial
	}()
	ctx, cancel := context.WithTimeout(parent, r.config.Timeout)
	defer cancel()
	executionDirectory := workspace
	verificationRoot := ""
	if input.ReadOnly {
		verificationRoot, err = r.verificationWorkspace(input, workspace)
		if err != nil {
			return nil, err
		}
		executionDirectory = filepath.Join(verificationRoot, "source")
		proof.VerificationPath = verificationRoot
		input.Instructions += fmt.Sprintf("\nExecution environment correction: the delivery source at %q is READ-ONLY. Your cwd %q is a disposable source copy prepared by Orbit. Run tests and builds here; generated files and caches may be written only under %q. Use git -C %q to inspect the original patch. Do not edit source copies to make tests pass. Never use a hardcoded /tmp directory; use $TMPDIR. Network remains disabled. This overrides earlier generic instructions about /tmp or a fully read-only execution directory.", workspace, executionDirectory, verificationRoot, workspace)
	}
	cmd := exec.CommandContext(ctx, r.command, "app-server")
	// Stop shell/test subprocesses as well as the RPC parent before collecting
	// evidence; otherwise a cancelled command could keep mutating the worktree.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = time.Second
	cmd.Dir = executionDirectory
	environment, err := r.environment(input.TenantID, workspace)
	if err != nil {
		return nil, err
	}
	cmd.Env = environment
	if input.ReadOnly {
		cmd.Env = verificationEnvironment(environment, verificationRoot)
	}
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
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start Codex App Server: %w", err)
	}
	stderrDone := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(io.LimitReader(stderr, 64<<10))
		stderrDone <- strings.TrimSpace(string(data))
	}()
	client := newRPCClient(stdin, stdout)
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()

	var initialized json.RawMessage
	if err := client.call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "orbit", "title": "Orbit Dev Agent", "version": "0.1.0"}}, &initialized, nil); err != nil {
		return nil, withStderr(err, stderrDone)
	}
	if err := client.notify("initialized", map[string]any{}); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(r.config.Model)
	if model == "" && r.config.DiscoverModel {
		var models struct {
			Data []struct {
				Model     string `json:"model"`
				IsDefault bool   `json:"isDefault"`
			} `json:"data"`
		}
		if err := client.call(ctx, "model/list", map[string]any{"limit": 100, "includeHidden": false}, &models, nil); err != nil {
			return nil, fmt.Errorf("discover account Codex models: %w", err)
		}
		for _, candidate := range models.Data {
			if candidate.IsDefault && candidate.Model != "" {
				model = candidate.Model
				break
			}
		}
		if model == "" {
			return nil, errors.New("Codex account returned no default model; set CODEX_MODEL to an available model")
		}
	}
	proof.Model = model

	threadID, err := r.recoverThread(input)
	if err != nil {
		return nil, err
	}
	partial.ThreadID = threadID
	threadParams := map[string]any{
		"cwd": executionDirectory, "approvalPolicy": "never", "sandbox": "workspace-write",
		"developerInstructions": roleInstructions(input),
	}
	if model != "" {
		threadParams["model"] = model
	}
	if threadID == "" {
		var started struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if err := client.call(ctx, "thread/start", threadParams, &started, nil); err != nil {
			return nil, withStderr(err, stderrDone)
		}
		threadID = started.Thread.ID
		partial.ThreadID = threadID
		if threadID == "" {
			return nil, errors.New("Codex App Server returned no thread id")
		}
		// Persist before turn/start: the control API may disappear before the
		// execution response returns, but the next lease holder must resume this
		// native thread rather than open a duplicate session.
		if err := r.saveThread(input, threadID); err != nil {
			return nil, fmt.Errorf("save Codex native thread before execution: %w", err)
		}
	} else {
		threadParams["threadId"] = threadID
		var resumed json.RawMessage
		if err := client.call(ctx, "thread/resume", threadParams, &resumed, nil); err != nil {
			return nil, withStderr(err, stderrDone)
		}
		if err := r.saveThread(input, threadID); err != nil {
			return nil, fmt.Errorf("save resumed Codex native thread: %w", err)
		}
	}

	prompt := buildPrompt(input)
	turn := map[string]any{
		"threadId":       threadID,
		"input":          []map[string]any{{"type": "text", "text": prompt}},
		"cwd":            executionDirectory,
		"approvalPolicy": "never",
		"sandboxPolicy":  map[string]any{"type": "workspaceWrite", "writableRoots": []string{workspace}, "networkAccess": false},
	}
	if input.ReadOnly {
		turn["sandboxPolicy"] = verificationPolicy(verificationRoot)
	}
	if model != "" {
		turn["model"] = model
	}
	var turnStarted json.RawMessage
	var eventSeq int64
	handle := func(message rpcMessage) (bool, error) {
		if message.Method == "" {
			return false, nil
		}
		eventSeq++
		trace.add(Event{Seq: eventSeq, Method: message.Method, Params: message.Params})
		if message.ID != nil {
			// Orbit never silently escalates a coding worker. With approvalPolicy=never
			// this is defensive handling for a future server-side approval request.
			return false, client.respond(*message.ID, map[string]any{"decision": "decline"}, nil)
		}
		if message.Method == "item/completed" {
			if text := agentMessageText(message.Params); text != "" {
				partial.Response = text
			}
			if command, ok := commandEvidence(message.Params); ok {
				proof.Commands = append(proof.Commands, command)
			}
		}
		if message.Method == "turn/completed" {
			var payload struct {
				Turn struct {
					Status string `json:"status"`
				} `json:"turn"`
			}
			if json.Unmarshal(message.Params, &payload) == nil && payload.Turn.Status != "" {
				proof.TurnStatus = payload.Turn.Status
			}
			return true, turnError(message.Params)
		}
		return false, nil
	}
	if err := client.call(ctx, "turn/start", turn, &turnStarted, handle); err != nil {
		return nil, withStderr(err, stderrDone)
	}
	if proof.TurnStatus == "completed" {
		return partial, nil
	}
	if err := client.listen(ctx, handle); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, withStderr(err, stderrDone)
	}
	return partial, nil
}

func (r *AppServer) workspace(tenant, run string) (string, error) {
	root := filepath.Clean(r.config.WorkspaceRoot)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return "", errors.New("Codex source workspace must be a Git repository")
	}
	workspace := filepath.Join(r.config.DataRoot, "codex-worktrees", tenant, run)
	// Before Orbit had a source baseline, runs were copied into standalone Git
	// repositories. Preserve such a workspace for audit, but recreate the active
	// run as a real worktree once the source repository has HEAD.
	if info, err := os.Stat(filepath.Join(workspace, ".git")); err == nil && info.IsDir() && exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD").Run() == nil {
		legacy := workspace + ".legacy-" + time.Now().UTC().Format("20060102T150405Z")
		if err := os.Rename(workspace, legacy); err != nil {
			return "", fmt.Errorf("archive legacy Codex workspace: %w", err)
		}
	}
	if _, err := os.Stat(workspace); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(workspace), 0o750); err != nil {
			return "", err
		}
		if exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD").Run() == nil {
			branch := "orbit/" + tenant + "/" + run
			args := []string{"-C", root, "worktree", "add"}
			if exec.Command("git", "-C", root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil {
				args = append(args, workspace, branch)
			} else {
				args = append(args, "-b", branch, workspace, "HEAD")
			}
			command := exec.Command("git", args...)
			if output, err := command.CombinedOutput(); err != nil {
				return "", fmt.Errorf("create isolated Git worktree: %w: %s", err, strings.TrimSpace(string(output)))
			}
		} else if err := createUnbornRepositorySnapshot(root, workspace); err != nil {
			return "", fmt.Errorf("create isolated source snapshot: %w", err)
		}
	} else if err != nil {
		return "", err
	}
	return workspace, nil
}

// createUnbornRepositorySnapshot supports a brand-new source repository that
// does not have HEAD yet. It never mutates the source tree: files are copied to
// the run workspace and committed there as an internal baseline for patch
// collection. Generated dependency/build directories are intentionally omitted.
func createUnbornRepositorySnapshot(root, workspace string) error {
	excluded := map[string]bool{".git": true, "node_modules": true, ".next": true, "dist": true, "coverage": true}
	if err := os.MkdirAll(workspace, 0o750); err != nil {
		return err
	}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		if entry.IsDir() && excluded[entry.Name()] {
			return filepath.SkipDir
		}
		destination := filepath.Join(workspace, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(destination, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, destination)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		source, err := os.Open(path)
		if err != nil {
			return err
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			_ = source.Close()
			return err
		}
		_, copyErr := io.Copy(output, source)
		sourceCloseErr := source.Close()
		closeErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		if sourceCloseErr != nil {
			return sourceCloseErr
		}
		return closeErr
	}); err != nil {
		return err
	}
	commands := [][]string{{"init", "-q"}, {"config", "user.email", "orbit@localhost"}, {"config", "user.name", "Orbit Runtime"}, {"add", "-A"}, {"commit", "--allow-empty", "-qm", "Orbit isolated baseline"}}
	for _, args := range commands {
		command := exec.Command("git", append([]string{"-C", workspace}, args...)...)
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(output)))
		}
	}
	return nil
}

func collectChanges(ctx context.Context, workspace string) (string, []string) {
	patch, files, _ := collectChangesFromBase(ctx, workspace, "HEAD")
	return patch, files
}

func collectChangesFromBase(ctx context.Context, workspace, base string) (string, []string, error) {
	if err := exec.CommandContext(ctx, "git", "-C", workspace, "add", "-N", ".").Run(); err != nil {
		return "", nil, fmt.Errorf("index untracked files: %w", err)
	}
	diff := exec.CommandContext(ctx, "git", "-C", workspace, "diff", "--binary", "--no-ext-diff", base)
	patch, err := diff.Output()
	if err != nil {
		return "", nil, fmt.Errorf("collect Git diff: %w", err)
	}
	status := exec.CommandContext(ctx, "git", "-C", workspace, "diff", "--name-only", "-z", base)
	lines, err := status.Output()
	if err != nil {
		return string(patch), nil, fmt.Errorf("collect changed files: %w", err)
	}
	changed := []string{}
	for _, line := range strings.Split(string(lines), "\x00") {
		if line != "" {
			changed = append(changed, line)
		}
	}
	return string(patch), changed, nil
}

func gitValue(ctx context.Context, workspace string, args ...string) string {
	data, err := exec.CommandContext(ctx, "git", append([]string{"-C", workspace}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// The OS lock covers worktree creation as well as execution, including Runner
// processes sharing DataRoot. Independent role sessions use the same run tree.
func (r *AppServer) lockWorkspace(tenant, run string) (func(), error) {
	dir := filepath.Join(r.config.DataRoot, "codex-locks", tenant)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, run+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, errors.New("Codex run workspace is already executing; retry after the active role finishes")
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN); _ = file.Close() }, nil
}

func (r *AppServer) baseCommit(tenant, run, workspace string) (string, error) {
	path := filepath.Join(r.config.DataRoot, "codex-locks", tenant, run+".base")
	if data, err := os.ReadFile(path); err == nil {
		base := strings.TrimSpace(string(data))
		if len(base) != 40 && len(base) != 64 {
			return "", errors.New("invalid saved Codex baseline")
		}
		return base, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := gitValue(ctx, workspace, "rev-parse", "HEAD")
	if base == "" {
		return "", errors.New("Codex workspace has no recoverable Git baseline")
	}
	if err := os.WriteFile(path, []byte(base+"\n"), 0o600); err != nil {
		return "", err
	}
	return base, nil
}

func (r *AppServer) environment(tenant, workspace string) ([]string, error) {
	env := make([]string, 0, 12)
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "TZ"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	codexHome := strings.TrimSpace(r.config.CodexHome)
	if codexHome == "" {
		codexHome = filepath.Join(r.config.DataRoot, "codex", tenant)
	} else if expanded, err := filepath.Abs(codexHome); err == nil {
		codexHome = expanded
	}
	_ = os.MkdirAll(codexHome, 0o700)
	env = append(env, "CODEX_HOME="+codexHome, "ORBIT_TENANT_ID="+tenant, "ORBIT_CODEX_WORKSPACE="+workspace)
	if strings.TrimSpace(r.config.CodexHome) != "" {
		return env, nil
	}
	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if r.config.ResolveAPIKey != nil {
		resolved, err := r.config.ResolveAPIKey(tenant)
		if err != nil && apiKey == "" {
			return nil, fmt.Errorf("resolve tenant Codex credential: %w", err)
		}
		if strings.TrimSpace(resolved) != "" {
			apiKey = strings.TrimSpace(resolved)
		}
	}
	if apiKey == "" {
		return nil, errors.New("tenant Codex credential is not configured")
	}
	env = append(env, "OPENAI_API_KEY="+apiKey)
	return env, nil
}

func buildPrompt(in ExecuteRequest) string {
	return roleInstructions(in) + "\n\nObjective: " + in.Objective + "\nInstructions: " + in.Instructions + "\nOrbit context: " + string(in.Context)
}

func roleInstructions(in ExecuteRequest) string {
	policy := "You are an Orbit governed software-engineering worker. Work only inside the provided workspace. Never access production credentials, deploy, merge, or push. Report actual commands, results, and remaining risks; do not claim tests passed without running them."
	if in.ReadOnly {
		policy += " This is an independent verification/review role with READ-ONLY delivery source. Do not edit source files, alter Git state, or fix issues. Orbit supplies a disposable source copy and a narrowly writable verification directory for tests, generated build output and caches. Do not edit the copy's source to change test outcomes. Use the supplied TMPDIR, not global /tmp. If a check exceeds this boundary or lacks dependencies, report blocked; never escalate permissions."
	} else {
		policy += " Inspect the repository before editing. Implement the requested change and run proportionate tests."
	}
	return policy + "\nRole: " + in.Role + "\nStep: " + in.StepID
}

func commandEvidence(raw json.RawMessage) (CommandEvidence, bool) {
	var payload struct {
		Item struct {
			Type     string `json:"type"`
			Command  string `json:"command"`
			Output   string `json:"aggregatedOutput"`
			ExitCode *int   `json:"exitCode"`
			Status   string `json:"status"`
		} `json:"item"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Item.Type != "commandExecution" {
		return CommandEvidence{}, false
	}
	return CommandEvidence{Command: payload.Item.Command, Output: payload.Item.Output, ExitCode: payload.Item.ExitCode, Status: payload.Item.Status}, true
}

func safeID(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 160 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func agentMessageText(raw json.RawMessage) string {
	var payload struct {
		Item struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Content string `json:"content"`
		} `json:"item"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Item.Type != "agentMessage" {
		return ""
	}
	if payload.Item.Text != "" {
		return payload.Item.Text
	}
	return payload.Item.Content
}

func turnError(raw json.RawMessage) error {
	var payload struct {
		Turn struct {
			Status string          `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"turn"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return errors.New("Codex returned an invalid turn completion event")
	}
	if payload.Turn.Status == "failed" || payload.Turn.Status == "cancelled" || payload.Turn.Status == "interrupted" {
		return fmt.Errorf("Codex turn %s: %s", payload.Turn.Status, strings.TrimSpace(string(payload.Turn.Error)))
	}
	if payload.Turn.Status != "completed" {
		return fmt.Errorf("Codex returned unconfirmed turn status %q", payload.Turn.Status)
	}
	return nil
}

func withStderr(err error, stderr <-chan string) error {
	select {
	case detail := <-stderr:
		if detail != "" {
			return fmt.Errorf("%w: %s", err, detail)
		}
	default:
	}
	return err
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type rpcClient struct {
	writer io.Writer
	scan   *bufio.Scanner
	nextID atomic.Int64
}

func newRPCClient(writer io.Writer, reader io.Reader) *rpcClient {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	return &rpcClient{writer: writer, scan: scanner}
}

func (c *rpcClient) send(value any) error { return json.NewEncoder(c.writer).Encode(value) }
func (c *rpcClient) notify(method string, params any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}
func (c *rpcClient) respond(id int64, result any, failure any) error {
	message := map[string]any{"jsonrpc": "2.0", "id": id}
	if failure != nil {
		message["error"] = failure
	} else {
		message["result"] = result
	}
	return c.send(message)
}

func (c *rpcClient) call(ctx context.Context, method string, params any, output any, onMessage func(rpcMessage) (bool, error)) error {
	id := c.nextID.Add(1)
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if !c.scan.Scan() {
			if err := c.scan.Err(); err != nil {
				return err
			}
			return io.ErrUnexpectedEOF
		}
		var message rpcMessage
		if err := json.Unmarshal(c.scan.Bytes(), &message); err != nil {
			continue
		}
		if message.ID != nil && *message.ID == id && message.Method == "" {
			if message.Error != nil {
				return fmt.Errorf("Codex RPC %s failed (%d): %s", method, message.Error.Code, message.Error.Message)
			}
			if output != nil && len(message.Result) > 0 {
				return json.Unmarshal(message.Result, output)
			}
			return nil
		}
		if onMessage != nil {
			done, err := onMessage(message)
			if err != nil {
				return err
			}
			if done {
				return nil
			}
		}
	}
}

func (c *rpcClient) listen(ctx context.Context, onMessage func(rpcMessage) (bool, error)) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if !c.scan.Scan() {
			if err := c.scan.Err(); err != nil {
				return err
			}
			return io.ErrUnexpectedEOF
		}
		var message rpcMessage
		if err := json.Unmarshal(c.scan.Bytes(), &message); err != nil {
			continue
		}
		done, err := onMessage(message)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
}
