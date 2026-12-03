package codexapp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppServerExecutesInIsolatedWorktreeAndCollectsPatch(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	root := t.TempDir()
	repository := filepath.Join(root, "source")
	if err := os.MkdirAll(repository, 0o750); err != nil {
		t.Fatal(err)
	}
	run(t, repository, "git", "init", "-q")
	run(t, repository, "git", "config", "user.email", "orbit@example.test")
	run(t, repository, "git", "config", "user.name", "Orbit Test")
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# Orbit\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	run(t, repository, "git", "add", "README.md")
	run(t, repository, "git", "commit", "-qm", "initial")

	fake := filepath.Join(root, "fake-codex")
	script := `#!/bin/sh
read initialize
echo '{"jsonrpc":"2.0","id":1,"result":{"userAgent":"fake"}}'
read initialized
read thread
case "$thread" in
  *thread/start*) echo '{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"thr_test"}}}' ;;
  *) echo '{"jsonrpc":"2.0","id":2,"result":{}}' ;;
esac
read turn
echo '{"jsonrpc":"2.0","id":3,"result":{"turn":{"id":"turn_test"}}}'
printf 'implemented\n' > feature.txt
echo '{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"type":"agentMessage","text":"implemented and tested"}}}'
echo '{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}'
while read rest; do :; done
`
	if err := os.WriteFile(fake, []byte(script), 0o750); err != nil {
		t.Fatal(err)
	}
	runtime := New(Config{Command: fake, DataRoot: filepath.Join(root, "data"), WorkspaceRoot: repository, Timeout: 10 * time.Second})
	if status := runtime.Status(); status.State != "ready" {
		t.Fatalf("status = %+v", status)
	}
	result, err := runtime.Execute(context.Background(), ExecuteRequest{TenantID: "tenant_a", RunID: "run_1", WorkspaceID: "orbit", AgentID: "agent_dev", Objective: "implement feature"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ThreadID != "thr_test" || result.Response != "implemented and tested" {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(result.Patch, "feature.txt") || len(result.ChangedFiles) != 1 || result.ChangedFiles[0] != "feature.txt" {
		t.Fatalf("changes = %q / %#v", result.Patch, result.ChangedFiles)
	}
	if _, err := os.Stat(filepath.Join(repository, "feature.txt")); !os.IsNotExist(err) {
		t.Fatalf("source repository was modified: %v", err)
	}
	worktree := filepath.Join(root, "data", "codex-worktrees", "tenant_a", "run_1")
	branch := exec.Command("git", "-C", worktree, "branch", "--show-current")
	if output, err := branch.Output(); err != nil || strings.TrimSpace(string(output)) != "orbit/tenant_a/run_1" {
		t.Fatalf("worktree branch = %q, %v", output, err)
	}

	resumed, err := runtime.Execute(context.Background(), ExecuteRequest{TenantID: "tenant_a", RunID: "run_1", ThreadID: result.ThreadID, WorkspaceID: "orbit", AgentID: "agent_dev", Objective: "continue"})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.ThreadID != result.ThreadID {
		t.Fatalf("resumed thread = %q", resumed.ThreadID)
	}
}

func TestWorkspaceArchivesLegacySnapshotAfterSourceGetsHead(t *testing.T) {
	root := t.TempDir()
	repository := filepath.Join(root, "source")
	run(t, root, "git", "init", "-q", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("baseline\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	runtime := New(Config{Command: "git", DataRoot: filepath.Join(root, "data"), WorkspaceRoot: repository})
	legacy, err := runtime.workspace("tenant_a", "run_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(legacy, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("expected standalone legacy repository: %v", err)
	}
	run(t, repository, "git", "config", "user.email", "orbit@example.test")
	run(t, repository, "git", "config", "user.name", "Orbit Test")
	run(t, repository, "git", "add", "README.md")
	run(t, repository, "git", "commit", "-qm", "baseline")
	active, err := runtime.workspace("tenant_a", "run_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(active, ".git")); err != nil || info.IsDir() {
		t.Fatalf("expected linked worktree metadata file: %v", err)
	}
	matches, _ := filepath.Glob(active + ".legacy-*")
	if len(matches) != 1 {
		t.Fatalf("legacy archives = %#v", matches)
	}
}

func TestAppServerRejectsUnsafeScope(t *testing.T) {
	runtime := &AppServer{}
	if safeID("../../tenant") {
		t.Fatal("unsafe identifier accepted")
	}
	if _, err := runtime.workspace("../tenant", "run"); err == nil {
		t.Fatal("unsafe workspace accepted")
	}
}

func TestLocalCodexLoginDoesNotRequireAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	root := t.TempDir()
	repository := filepath.Join(root, "source")
	codexHome := filepath.Join(root, "codex-home")
	if err := os.MkdirAll(filepath.Join(repository, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	runtime := New(Config{Command: "git", DataRoot: filepath.Join(root, "data"), WorkspaceRoot: repository, CodexHome: codexHome})
	environment, err := runtime.environment("tenant_a", repository)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(environment, "\n")
	if !strings.Contains(joined, "CODEX_HOME="+codexHome) || strings.Contains(joined, "OPENAI_API_KEY=") {
		t.Fatalf("unexpected local environment: %s", joined)
	}
	status := runtime.Status()
	if status.AuthMode != "local_codex_login" || status.ExecutionHost != "local_mac" {
		t.Fatalf("status = %+v", status)
	}
}

func TestWorkspaceSnapshotsRepositoryWithoutHead(t *testing.T) {
	root := t.TempDir()
	repository := filepath.Join(root, "source")
	if err := os.MkdirAll(filepath.Join(repository, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	// Use a real unborn repository while keeping every source file untracked.
	run(t, repository, "git", "init", "-q")
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("unborn\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repository, "node_modules", "ignored"), 0o750); err != nil {
		t.Fatal(err)
	}
	runtime := New(Config{Command: "git", DataRoot: filepath.Join(root, "data"), WorkspaceRoot: repository})
	workspace, err := runtime.workspace("tenant_a", "run_unborn")
	if err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(workspace, "README.md")); err != nil || string(content) != "unborn\n" {
		t.Fatalf("snapshot content = %q, %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("generated dependency directory copied: %v", err)
	}
	run(t, workspace, "git", "rev-parse", "--verify", "HEAD")
	if _, err := os.Stat(filepath.Join(repository, "README.md")); err != nil {
		t.Fatalf("source changed: %v", err)
	}
}

func run(t *testing.T, dir, command string, args ...string) {
	t.Helper()
	cmd := exec.Command(command, args...)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", command, err, output)
	}
}
