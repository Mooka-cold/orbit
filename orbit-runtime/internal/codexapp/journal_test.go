package codexapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerRestartRecoversNativeThreadWithoutControlPlaneSessionID(t *testing.T) {
	runtime, _ := evidenceRuntime(t, `read initialize
echo '{"id":1,"result":{}}'
read initialized
read thread
case "$thread" in
  *thread/start*) printf 'start\n' >> fake-transcript; echo '{"id":2,"result":{"thread":{"id":"native-journal-thread"}}}' ;;
  *thread/resume*) printf 'resume\n' >> fake-transcript; echo '{"id":2,"result":{}}' ;;
  *) exit 1 ;;
esac
read turn
if [ ! -f fake-crashed ]; then
  printf 'partial source change\n' > feature.txt
  touch fake-crashed
  exit 1
fi
echo '{"id":3,"result":{"turn":{"id":"turn-recovered"}}}'
echo '{"method":"turn/completed","params":{"turn":{"status":"completed"}}}'
while read rest; do :; done
`)
	input := ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", StepID: "develop", Role: "developer", AgentID: "dev"}
	first, err := runtime.Execute(context.Background(), input)
	if err == nil || first == nil || first.ThreadID != "native-journal-thread" {
		t.Fatalf("missing crash result: %+v %v", first, err)
	}
	path, _ := runtime.journalPath(input)
	journal, err := readThreadJournal(path)
	if err != nil || journal.ThreadID != "native-journal-thread" {
		t.Fatalf("thread was not saved before turn: %+v %v", journal, err)
	}
	// Simulate losing the HTTP result and recreating the Runner with only its
	// persistent data directory. The control plane still has no ThreadID.
	restarted := New(runtime.config)
	second, err := restarted.Execute(context.Background(), input)
	if err != nil || second.ThreadID != "native-journal-thread" {
		t.Fatalf("recovery result=%+v err=%v", second, err)
	}
	workspace := filepath.Join(runtime.config.DataRoot, "codex-worktrees", "tenant", "run")
	transcript, err := os.ReadFile(filepath.Join(workspace, "fake-transcript"))
	if err != nil || string(transcript) != "start\nresume\n" {
		t.Fatalf("duplicate native thread started: %q %v", transcript, err)
	}
	for _, change := range []func(*ExecuteRequest){
		func(in *ExecuteRequest) { in.StepID = "test" },
		func(in *ExecuteRequest) { in.Role = "review" },
		func(in *ExecuteRequest) { in.AgentID = "different-dev" },
		func(in *ExecuteRequest) { in.ReadOnly = true },
	} {
		scoped := input
		change(&scoped)
		if id, err := restarted.recoverThread(scoped); err != nil || id != "" {
			t.Fatalf("reused native thread across identity boundary: %+v %q %v", scoped, id, err)
		}
	}
	// The same run still shares its source tree, but another role/step must
	// create an independent native conversation.
	for _, scoped := range []ExecuteRequest{
		{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", StepID: "test", Role: "tester", AgentID: "test", ReadOnly: true},
		{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", StepID: "review", Role: "reviewer", AgentID: "review", ReadOnly: true},
	} {
		if _, err := restarted.Execute(context.Background(), scoped); err != nil {
			t.Fatal(err)
		}
	}
	transcript, _ = os.ReadFile(filepath.Join(workspace, "fake-transcript"))
	if string(transcript) != "start\nresume\n" {
		t.Fatalf("verification role wrote into delivery source: %q", transcript)
	}
}

func TestExplicitThreadCannotBorrowDifferentRoleJournal(t *testing.T) {
	runtime, _ := evidenceRuntime(t, "")
	input := ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", StepID: "develop", Role: "developer", AgentID: "dev"}
	if err := runtime.saveThread(input, "native-developer"); err != nil {
		t.Fatal(err)
	}
	input.ThreadID = "native-new-explicit"
	if id, err := runtime.recoverThread(input); err != nil || id != input.ThreadID {
		t.Fatalf("explicit thread did not take precedence: %q %v", id, err)
	}
	input.ThreadID = "native-developer"
	input.Role = "reviewer"
	if _, err := runtime.recoverThread(input); err == nil || !strings.Contains(err.Error(), "different step, role") {
		t.Fatalf("cross-role explicit thread accepted: %v", err)
	}
}

func TestUnsafeStepRejectedBeforeCreatingJournal(t *testing.T) {
	runtime, _ := evidenceRuntime(t, "")
	_, err := runtime.Execute(context.Background(), ExecuteRequest{TenantID: "tenant", RunID: "run", WorkspaceID: "orbit", StepID: "../../escape"})
	if err == nil || !strings.Contains(err.Error(), "step id") {
		t.Fatalf("unsafe step accepted: %v", err)
	}
}
