package codexapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func evidenceRuntime(t *testing.T, script string) (*AppServer, string) {
	t.Helper()
	root := t.TempDir()
	repository := filepath.Join(root, "source")
	run(t, root, "git", "init", "-q", repository)
	run(t, repository, "git", "config", "user.email", "orbit@example.test")
	run(t, repository, "git", "config", "user.name", "Orbit Test")
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("baseline\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, repository, "git", "add", ".")
	run(t, repository, "git", "commit", "-qm", "baseline")
	fake := filepath.Join(root, "fake-codex")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(Config{Command: fake, DataRoot: filepath.Join(root, "data"), WorkspaceRoot: repository, CodexHome: filepath.Join(root, "home"), Timeout: 10 * time.Second}), root
}

const fakeHandshake = `read initialize
echo '{"id":1,"result":{}}'
read initialized
read thread
echo '{"id":2,"result":{"thread":{"id":"thread-proof"}}}'
read turn
echo '{"id":3,"result":{"turn":{"id":"turn-proof"}}}'
`

func TestLocalRunnerSelectsAccountDefaultInsteadOfStaleConfig(t *testing.T) {
	runtime, _ := evidenceRuntime(t, `read initialize
echo '{"id":1,"result":{}}'
read initialized
read models
case "$models" in *model/list*) : ;; *) exit 1 ;; esac
echo '{"id":2,"result":{"data":[{"model":"account-default","isDefault":true}]}}'
read thread
case "$thread" in *'"model":"account-default"'*) : ;; *) exit 1 ;; esac
echo '{"id":3,"result":{"thread":{"id":"thread-model"}}}'
read turn
case "$turn" in *'"model":"account-default"'*) : ;; *) exit 1 ;; esac
echo '{"id":4,"result":{"turn":{"id":"turn-model"}}}'
echo '{"method":"turn/completed","params":{"turn":{"status":"completed"}}}'
while read rest; do :; done
`)
	runtime.config.DiscoverModel = true
	result, err := runtime.Execute(context.Background(), ExecuteRequest{TenantID: "tenant", RunID: "model_run", WorkspaceID: "orbit"})
	if err != nil {
		t.Fatal(err)
	}
	var proof ExecutionEvidence
	_ = json.Unmarshal(result.Evidence, &proof)
	if proof.Model != "account-default" {
		t.Fatalf("selected model missing from evidence: %+v", proof)
	}
}

func TestFailedTurnRetainsPatchCommandsAndResponse(t *testing.T) {
	runtime, _ := evidenceRuntime(t, fakeHandshake+`
printf 'partial implementation\n' > 'feature with spaces.txt'
echo '{"method":"item/completed","params":{"item":{"type":"commandExecution","command":"go test ./...","aggregatedOutput":"FAIL TestFeature","exitCode":1,"status":"failed"}}}'
echo '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"Tests failed; fix remains."}}}'
echo '{"method":"turn/completed","params":{"turn":{"status":"failed","error":{"message":"test failed"}}}}'
while read rest; do :; done
`)
	result, err := runtime.Execute(context.Background(), ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", Role: "developer", StepID: "implement"})
	if err == nil || result == nil {
		t.Fatalf("want partial result and error, got %+v, %v", result, err)
	}
	if result.ThreadID != "thread-proof" || result.Response != "Tests failed; fix remains." || !strings.Contains(result.Patch, "partial implementation") {
		t.Fatalf("missing failure proof: %+v", result)
	}
	var proof ExecutionEvidence
	if err := json.Unmarshal(result.Evidence, &proof); err != nil {
		t.Fatal(err)
	}
	if len(proof.Commands) != 1 || proof.Commands[0].ExitCode == nil || *proof.Commands[0].ExitCode != 1 || proof.Commands[0].Output != "FAIL TestFeature" {
		t.Fatalf("commands = %+v", proof.Commands)
	}
	if proof.TurnStatus != "failed" || proof.StepID != "implement" || proof.Role != "developer" || proof.BaseCommit == "" || proof.HeadCommit == "" || proof.PatchSHA256 == "" {
		t.Fatalf("proof = %+v", proof)
	}
	if len(result.ChangedFiles) != 1 || result.ChangedFiles[0] != "feature with spaces.txt" {
		t.Fatalf("files=%v", result.ChangedFiles)
	}
}

func TestCancelledTurnCollectsChangesWithFreshContext(t *testing.T) {
	runtime, root := evidenceRuntime(t, fakeHandshake+`
printf 'saved before interruption\n' > partial.txt
echo '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"Partial progress saved"}}}'
sleep 30
`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		path := filepath.Join(root, "data", "codex-worktrees", "tenant", "run", "partial.txt")
		for i := 0; i < 1000; i++ {
			if _, err := os.Stat(path); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	result, err := runtime.Execute(ctx, ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit"})
	if !errors.Is(err, context.Canceled) || result == nil || !strings.Contains(result.Patch, "saved before interruption") {
		t.Fatalf("cancel proof=%+v err=%v", result, err)
	}
	var proof ExecutionEvidence
	_ = json.Unmarshal(result.Evidence, &proof)
	if proof.TurnStatus != "interrupted" {
		t.Fatalf("turn status=%q", proof.TurnStatus)
	}
}

func TestReadOnlyUsesIsolatedBuildPolicyAndIndependentRoleThread(t *testing.T) {
	runtime, _ := evidenceRuntime(t, `read initialize
echo '{"id":1,"result":{}}'
read initialized
read thread
case "$thread" in
  *codex-verification*'"sandbox":"workspace-write"'*) : ;;
  *) echo '{"id":2,"error":{"code":-1,"message":"expected isolated verification cwd"}}'; exit ;;
esac
echo '{"id":2,"result":{"thread":{"id":"thread-review"}}}'
read turn
case "$turn" in
  *'"excludeSlashTmp":true'*'"excludeTmpdirEnvVar":true'*'"networkAccess":false'*'"type":"workspaceWrite"'*) : ;;
  *) echo '{"id":3,"error":{"code":-1,"message":"expected bounded build policy"}}'; exit ;;
esac
echo '{"id":3,"result":{"turn":{"id":"turn-review"}}}'
echo '{"method":"item/completed","params":{"item":{"type":"commandExecution","command":"git diff --check","aggregatedOutput":"","exitCode":0,"status":"completed"}}}'
echo '{"method":"turn/completed","params":{"turn":{"status":"completed"}}}'
while read rest; do :; done
`)
	result, err := runtime.Execute(context.Background(), ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", Role: "review", StepID: "review", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.ThreadID != "thread-review" {
		t.Fatalf("thread=%s", result.ThreadID)
	}
	if !strings.Contains(buildPrompt(ExecuteRequest{ReadOnly: true}), "Do not edit source files") {
		t.Fatal("missing read-only instruction")
	}
	proof, ok := commandEvidence(json.RawMessage(`{"item":{"type":"commandExecution","command":"pending","status":"declined"}}`))
	if !ok || proof.ExitCode != nil {
		t.Fatalf("unknown command exit must remain unknown: %+v", proof)
	}
}

func TestWorkspaceLockRejectsConcurrentRolesAndReleases(t *testing.T) {
	runtime, _ := evidenceRuntime(t, "")
	unlock, err := runtime.lockWorkspace("tenant", "run")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.lockWorkspace("tenant", "run"); err == nil {
		unlock()
		t.Fatal("concurrent workspace execution accepted")
	}
	unlock()
	unlock, err = runtime.lockWorkspace("tenant", "run")
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestEvidenceBaselineSurvivesCommitsAndRoleChanges(t *testing.T) {
	runtime, _ := evidenceRuntime(t, fakeHandshake+`
printf 'delivered feature\n' > feature.txt
echo '{"method":"turn/completed","params":{"turn":{"status":"completed"}}}'
while read rest; do :; done
`)
	input := ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", Role: "developer"}
	first, err := runtime.Execute(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	var before ExecutionEvidence
	_ = json.Unmarshal(first.Evidence, &before)
	run(t, before.WorkspacePath, "git", "add", ".")
	run(t, before.WorkspacePath, "git", "commit", "-qm", "delivered feature")
	input.Role, input.ReadOnly = "review", true
	second, err := runtime.Execute(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	var after ExecutionEvidence
	_ = json.Unmarshal(second.Evidence, &after)
	if before.BaseCommit != after.BaseCommit || after.HeadCommit == after.BaseCommit || !strings.Contains(second.Patch, "delivered feature") {
		t.Fatalf("committed delivery disappeared from evidence: before=%+v after=%+v patch=%q", before, after, second.Patch)
	}
}

type failedRuntime struct{}

func (failedRuntime) Status() Status { return Status{State: "ready"} }
func (failedRuntime) Execute(context.Context, ExecuteRequest) (*ExecuteResult, error) {
	return &ExecuteResult{ThreadID: "thread-failed", Patch: "failure patch", Evidence: json.RawMessage(`{"turn_status":"failed"}`)}, errors.New("execution failed")
}

func TestRemoteRetainsPartialResultOnFailure(t *testing.T) {
	remote, err := NewRemote("http://runner.test", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	remote.client.Transport = handlerTransport{Handler(failedRuntime{}, "test-token")}
	result, err := remote.Execute(context.Background(), ExecuteRequest{})
	if err == nil || result == nil || result.ThreadID != "thread-failed" || result.Patch != "failure patch" || len(result.Evidence) == 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

type handlerTransport struct{ handler http.Handler }

func (transport handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, req)
	return recorder.Result(), nil
}
