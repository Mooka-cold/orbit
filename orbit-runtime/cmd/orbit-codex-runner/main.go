package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"orbit-runtime/internal/codexapp"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	addr := flag.String("addr", "0.0.0.0:8091", "address reachable from Docker Desktop")
	workspace := flag.String("workspace", workingDirectory, "Orbit Git repository on this Mac")
	dataRoot := flag.String("data-root", filepath.Join(home, ".orbit", "codex-runner"), "isolated Codex worktree data")
	codexHome := flag.String("codex-home", filepath.Join(home, ".codex"), "existing local Codex home containing the ChatGPT login")
	command := flag.String("codex-command", "codex", "local Codex CLI")
	model := flag.String("model", strings.TrimSpace(os.Getenv("CODEX_MODEL")), "optional Codex model override")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	token := strings.TrimSpace(os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"))
	if token == "" {
		log.Error("codex-runner.token", "error", "ORBIT_RUNTIME_INTERNAL_TOKEN is required")
		os.Exit(1)
	}
	runtime := codexapp.New(codexapp.Config{
		Command: *command, DataRoot: *dataRoot, WorkspaceRoot: *workspace,
		CodexHome: *codexHome, Model: *model, DiscoverModel: strings.TrimSpace(*model) == "",
	})
	if status := runtime.Status(); status.State != "ready" {
		log.Error("codex-runner.unavailable", "error", status.LastError)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.Handle("/internal/codex/", codexapp.Handler(runtime, token))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","runtime":"local_codex"}`))
	})
	server := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 31 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Info("codex-runner.listening", "addr", *addr, "workspace", runtime.Status().WorkspaceRoot, "auth", "local_codex_login")
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("codex-runner.failed", "error", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}
