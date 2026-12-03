package agenttask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type ExecuteResult struct {
	Output   string
	ExitCode int
}

type Executor interface {
	Execute(ctx context.Context, taskID string, step int, command string) (ExecuteResult, error)
	Cleanup(context.Context, string, int) error
}

type DockerExecutor struct {
	Image    string
	WorkRoot string
}

func (e *DockerExecutor) Execute(ctx context.Context, taskID string, step int, command string) (ExecuteResult, error) {
	name := containerName(taskID, step)
	// A hard-killed runtime may leave a named container behind. Remove only
	// the deterministic container for this exact task/step before retrying.
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = e.Cleanup(cleanupCtx, taskID, step)
	cleanupCancel()
	workDir, err := filepath.Abs(filepath.Join(e.WorkRoot, taskID))
	if err != nil {
		return ExecuteResult{}, fmt.Errorf("resolve task workspace: %w", err)
	}
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		return ExecuteResult{}, fmt.Errorf("create task workspace: %w", err)
	}
	user := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	args := []string{
		"run", "--rm", "--name", name,
		"--network", "none", "--read-only", "--user", user,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"--pids-limit", "128", "--memory", "256m", "--cpus", "1",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
		"--mount", "type=bind,src=" + workDir + ",dst=/workspace",
		e.Image, "/bin/sh", "-lc", command,
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	result := ExecuteResult{Output: limitOutput(output.String(), 256*1024)}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, fmt.Errorf("container exited with code %d", result.ExitCode)
	}
	return result, fmt.Errorf("start docker: %w", err)
}

func (e *DockerExecutor) Cleanup(ctx context.Context, taskID string, step int) error {
	cmd := exec.CommandContext(ctx, "docker", "rm", "-f", containerName(taskID, step))
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil
		}
		return err
	}
	return nil
}

func containerName(taskID string, step int) string {
	safe := strings.NewReplacer("_", "-", "/", "-", "\\", "-").Replace(taskID)
	return "orbit-" + safe + "-" + strconv.Itoa(step)
}

func limitOutput(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n...[output truncated]"
}
