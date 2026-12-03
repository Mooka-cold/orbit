package main

import (
	"context"
	"encoding/base64"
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
	"orbit-runtime/internal/credential"
	"orbit-runtime/internal/enterprise"
)

func main() {
	addr := flag.String("addr", "0.0.0.0:8090", "private runtime worker address")
	dataRoot := flag.String("data-root", "/var/lib/orbit/enterprise", "tenant runtime data root")
	command := flag.String("dsh-command", "/opt/orbit-dsh/node_modules/.bin/dsh-jsonrpc-agent", "DSH JSON-RPC command")
	config := flag.String("dsh-config", "/opt/orbit-dsh/runtime.cordis.yml", "DSH composition")
	codexCommand := flag.String("codex-command", "codex", "Codex CLI containing the app-server command")
	codexWorkspace := flag.String("codex-workspace", "/workspace/orbit", "root repository workspace exposed to Orbit Dev Agent")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	key, err := masterKey()
	if err != nil {
		log.Error("runtime-worker.master-key", "error", err)
		os.Exit(1)
	}
	var credentials *credential.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		credentials, err = credential.NewPostgresStore(context.Background(), databaseURL, key)
	} else {
		credentials, err = credential.NewStore(filepath.Join(*dataRoot, "credentials"), key)
	}
	if err != nil {
		log.Error("runtime-worker.credentials", "error", err)
		os.Exit(1)
	}
	defer credentials.Close()
	provider := first(os.Getenv("DSH_PROVIDER"), "qwen")
	model := first(os.Getenv("DSH_MODEL"), "qwen3.8-max")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool := enterprise.NewRuntimePool(ctx, enterprise.RuntimeConfig{
		Command: *command, ConfigPath: *config, Provider: provider, Model: model, DataRoot: *dataRoot,
		BrokerURL: os.Getenv("ORBIT_BROKER_URL"), BrokerToken: os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"),
		ResolveCredential: func(tenantID, provider string) (enterprise.RuntimeCredential, error) {
			secret, err := credentials.Resolve(tenantID, provider)
			if err != nil {
				return enterprise.RuntimeCredential{}, err
			}
			return enterprise.RuntimeCredential{APIKey: secret.APIKey, BaseURL: secret.BaseURL, Model: secret.Model}, nil
		},
	})
	token := strings.TrimSpace(os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"))
	if token == "" {
		log.Error("runtime-worker.token", "error", "ORBIT_RUNTIME_INTERNAL_TOKEN is required")
		os.Exit(1)
	}
	codexRuntime := codexapp.New(codexapp.Config{Command: *codexCommand, DataRoot: *dataRoot, WorkspaceRoot: *codexWorkspace, Model: strings.TrimSpace(os.Getenv("CODEX_MODEL")), ResolveAPIKey: func(tenantID string) (string, error) {
		secret, err := credentials.Resolve(tenantID, "openai")
		if err != nil {
			return "", err
		}
		return secret.APIKey, nil
	}})
	handler := http.NewServeMux()
	handler.Handle("/internal/codex/", codexapp.Handler(codexRuntime, token))
	handler.Handle("/", enterprise.RuntimeHandler(pool, token))
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 31 * time.Minute}
	go func() {
		log.Info("runtime-worker.listening", "addr", *addr, "dsh", enterprise.PinnedDSHVersion, "codex_state", codexRuntime.Status().State)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("runtime-worker.failed", "error", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	_ = pool.Close(shutdown)
}

func masterKey() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("ORBIT_CREDENTIAL_MASTER_KEY"))
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("ORBIT_CREDENTIAL_MASTER_KEY must be base64 for exactly 32 bytes")
	}
	return decoded, nil
}
func first(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
