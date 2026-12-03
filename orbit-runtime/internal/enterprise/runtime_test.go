package enterprise

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntimeProcessCollectsOnePromptToIdle(t *testing.T) {
	serverInput, clientInput := io.Pipe()
	clientOutput, serverOutput := io.Pipe()
	process := newRuntimeProcess(&exec.Cmd{}, clientInput, clientOutput, emptyReader{}, 4)
	go process.readStdout()

	go func() {
		scanner := bufio.NewScanner(serverInput)
		if !scanner.Scan() {
			return
		}
		var request struct {
			ID int64 `json:"id"`
		}
		_ = json.Unmarshal(scanner.Bytes(), &request)
		frames := []any{
			map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"messageId": "msg_1"}},
			map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": "session_a", "event": map[string]any{"seq": 10, "type": "agent/inbox/spliced", "data": map[string]any{"inserted": []map[string]any{{"id": "msg_1"}}}}}},
			map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": "session_a", "event": map[string]any{"seq": 11, "type": "assistant/message", "data": map[string]any{"message": map[string]any{"content": []map[string]any{{"type": "text", "text": "hello"}}}}}}},
			map[string]any{"jsonrpc": "2.0", "method": "session.status", "params": map[string]any{"sessionId": "session_a", "status": "idle"}},
		}
		for _, frame := range frames {
			b, _ := json.Marshal(frame)
			_, _ = serverOutput.Write(append(b, '\n'))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var events []SessionEvent
	response, err := process.prompt(ctx, "session_a", "hi", func(event SessionEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if response != "hello" || len(events) != 2 || events[1].RuntimeSeq != 11 {
		t.Fatalf("unexpected prompt result response=%q events=%+v", response, events)
	}
}

func TestRuntimeProcessReturnsTurnFailureInsteadOfFalseIdleSuccess(t *testing.T) {
	serverInput, clientInput := io.Pipe()
	clientOutput, serverOutput := io.Pipe()
	process := newRuntimeProcess(&exec.Cmd{}, clientInput, clientOutput, emptyReader{}, 1)
	go process.readStdout()

	go func() {
		scanner := bufio.NewScanner(serverInput)
		if !scanner.Scan() {
			return
		}
		var request struct {
			ID int64 `json:"id"`
		}
		_ = json.Unmarshal(scanner.Bytes(), &request)
		frames := []any{
			map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"messageId": "msg_failed"}},
			map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": "session_failed", "event": map[string]any{"seq": 1, "type": "agent/inbox/spliced", "data": map[string]any{"inserted": []map[string]any{{"id": "msg_failed"}}}}}},
			map[string]any{"jsonrpc": "2.0", "method": "session.event", "params": map[string]any{"sessionId": "session_failed", "event": map[string]any{"seq": 2, "type": "turn/end", "data": map[string]any{"reason": map[string]any{"kind": "error", "error": map[string]any{"message": "provider rejected request", "code": "INVALID_REQUEST", "status": 400}}}}}},
			map[string]any{"jsonrpc": "2.0", "method": "session.status", "params": map[string]any{"sessionId": "session_failed", "status": "idle"}},
		}
		for _, frame := range frames {
			b, _ := json.Marshal(frame)
			_, _ = serverOutput.Write(append(b, '\n'))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := process.prompt(ctx, "session_failed", "hi", nil)
	if err == nil || !strings.Contains(err.Error(), "provider rejected request") || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("expected provider turn failure, got %v", err)
	}
}

type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, io.EOF }

func TestRuntimeEnvironmentDoesNotInheritUnrelatedSecrets(t *testing.T) {
	t.Setenv("ORBIT_DATABASE_PASSWORD", "must-not-cross-runtime-boundary")
	t.Setenv("ORBIT_CREDENTIAL_MASTER_KEY", "master-key-must-not-cross")
	t.Setenv("DEEPSEEK_API_KEY", "ambient-key-must-not-cross")
	env := runtimeEnv(
		RuntimeConfig{Provider: "qwen", BrokerURL: "http://api:8080", BrokerToken: "scoped-broker-token"},
		RuntimeCredential{APIKey: "tenant-model-key", BaseURL: "https://example.com/v1", Model: "qwen-test"},
		"tenant-a", "shared", "/workspace", "/sessions",
	)
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "ORBIT_DATABASE_PASSWORD") || strings.Contains(joined, "must-not-cross") {
		t.Fatal("runtime inherited an unrelated server secret")
	}
	if strings.Contains(joined, "ambient-key-must-not-cross") {
		t.Fatal("runtime inherited an ambient model credential instead of its tenant credential")
	}
	if !strings.Contains(joined, "QWEN_API_KEY=tenant-model-key") {
		t.Fatal("runtime did not receive its explicit model credential")
	}
	if !strings.Contains(joined, "ORBIT_TENANT_ID=tenant-a") || !strings.Contains(joined, "ORBIT_BROKER_TOKEN=scoped-broker-token") {
		t.Fatal("runtime did not receive its scoped Orbit broker identity")
	}
}

func TestRuntimePoolFreezesRelativeCommandAsAbsolutePath(t *testing.T) {
	root := t.TempDir()
	command := filepath.Join(root, "dsh-jsonrpc-agent")
	config := filepath.Join(root, "runtime.cordis.yml")
	if err := os.WriteFile(command, []byte("#!/bin/sh\n"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relativeCommand, err := filepath.Rel(workingDirectory, command)
	if err != nil {
		t.Fatal(err)
	}
	pool := NewRuntimePool(context.Background(), RuntimeConfig{Command: relativeCommand, ConfigPath: config})
	defer pool.Close(context.Background())
	if !filepath.IsAbs(pool.command) {
		t.Fatalf("runtime command must be absolute, got %q", pool.command)
	}
}
