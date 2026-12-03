package codexapp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerificationCopySeparatesSourceDependenciesSecretsAndCache(t *testing.T) {
	runtime, root := evidenceRuntime(t, "")
	source, err := runtime.workspace("tenant", "run")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"node_modules", ".next"} {
		if err := os.Mkdir(filepath.Join(source, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, ".env.local"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "source", "README.md"), filepath.Join(source, "host-link")); err != nil {
		t.Fatal(err)
	}
	first, err := runtime.verificationWorkspace(ExecuteRequest{TenantID: "tenant", RunID: "run"}, source)
	if err != nil {
		t.Fatal(err)
	}
	second, err := runtime.verificationWorkspace(ExecuteRequest{TenantID: "tenant", RunID: "run"}, source)
	if err != nil || first == second {
		t.Fatalf("attempts share scratch: %s %s %v", first, second, err)
	}
	copyPath := filepath.Join(first, "source")
	for _, absent := range []string{".git", ".next", ".env.local", "host-link"} {
		if _, err := os.Lstat(filepath.Join(copyPath, absent)); !os.IsNotExist(err) {
			t.Fatalf("copied forbidden %s: %v", absent, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(copyPath, "node_modules")); err != nil || target != filepath.Join(source, "node_modules") {
		t.Fatalf("dependencies: %s %v", target, err)
	}
	if err := os.WriteFile(filepath.Join(copyPath, "README.md"), []byte("scratch only"), 0o600); err != nil {
		t.Fatal(err)
	}
	if value, _ := os.ReadFile(filepath.Join(source, "README.md")); string(value) != "baseline\n" {
		t.Fatal("copy aliases source")
	}
	policy := verificationPolicy(first)
	encoded, _ := json.Marshal(policy)
	if strings.Contains(string(encoded), source) || policy["networkAccess"] != false || policy["excludeSlashTmp"] != true || policy["excludeTmpdirEnvVar"] != true {
		t.Fatalf("unsafe policy: %s", encoded)
	}
	env := verificationEnvironment([]string{"TMPDIR=/broad", "PATH=/bin"}, first)
	if strings.Contains(strings.Join(env, "\n"), "TMPDIR=/broad") || !strings.Contains(strings.Join(env, "\n"), "TMPDIR="+filepath.Join(first, "tmp")) {
		t.Fatalf("unsafe env: %v", env)
	}
}

// This uses the installed Codex executor, not a fake RPC server or model turn.
// It proves the OS sandbox permits scratch writes and rejects source/global
// tmp writes. No model inference, API key or account changes are involved.
func TestRealVerificationSandbox(t *testing.T) {
	if os.Getenv("ORBIT_TEST_REAL_CODEX_SANDBOX") != "1" {
		t.Skip("opt-in installed Codex sandbox check")
	}
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	fixture, _ := evidenceRuntime(t, "")
	source, err := fixture.workspace("tenant", "run")
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := fixture.verificationWorkspace(ExecuteRequest{TenantID: "tenant", RunID: "run"}, source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "app-server")
	cmd.Dir = filepath.Join(scratch, "source")
	cmd.Env = verificationEnvironment(os.Environ(), scratch)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	client := newRPCClient(in, out)
	var initialized json.RawMessage
	if err := client.call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "orbit_sandbox_test", "version": "0.1.0"}}, &initialized, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.notify("initialized", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	var result struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	// Expected permission failures are captured; the overall verification exits 0.
	script := `set -eu
printf 'build output' > "$TMPDIR/build-probe"
if (printf 'bad' > "$1/README.md") 2>/dev/null; then echo SOURCE_WRITABLE; exit 1; fi
if (printf 'bad' > /tmp/orbit-global-tmp-forbidden-probe) 2>/dev/null; then echo GLOBAL_TMP_WRITABLE; exit 1; fi
printf 'SCRATCH_WRITABLE_SOURCE_READONLY_GLOBAL_TMP_DENIED\n'`
	params := map[string]any{"command": []string{"/bin/sh", "-c", script, "orbit-sandbox-probe", source}, "cwd": filepath.Join(scratch, "source"), "sandboxPolicy": verificationPolicy(scratch), "timeoutMs": 20000}
	if err := client.call(ctx, "command/exec", params, &result, nil); err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || !strings.Contains(result.Stdout, "SCRATCH_WRITABLE_SOURCE_READONLY_GLOBAL_TMP_DENIED") {
		t.Fatalf("sandbox failure: %+v", result)
	}
	if content, _ := os.ReadFile(filepath.Join(source, "README.md")); string(content) != "baseline\n" {
		t.Fatal("original source modified")
	}
	t.Log(strings.TrimSpace(result.Stdout))
}
