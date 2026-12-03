// Command runtime-server starts the Orbit Runtime as an HTTP service.
// This is the entry point that the Next.js web UI talks to.
//
// Usage:
//
//	go run ./cmd/runtime-server --addr :8080
//
// On startup it seeds a few sample runs and per-agent memory so the UI is
// not empty. Seed data is deterministic — restart the process for a clean
// slate.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"orbit-runtime/internal/agenttask"
	"orbit-runtime/internal/api"
	"orbit-runtime/internal/artifactstore"
	"orbit-runtime/internal/auth"
	"orbit-runtime/internal/business"
	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/codexapp"
	"orbit-runtime/internal/credential"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/governance"
	"orbit-runtime/internal/intent"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/memory"
	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/pluginbroker"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/registry"
	"orbit-runtime/internal/requirement"
	"orbit-runtime/internal/runtimeadapter"
	"orbit-runtime/internal/service"
	"orbit-runtime/internal/skill"
	"orbit-runtime/internal/span"
	"orbit-runtime/internal/teammemory"
	"orbit-runtime/internal/work"
	"orbit-runtime/internal/workspace"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	dataDir := flag.String("data-dir", "./data/tasks", "durable task state directory")
	workDir := flag.String("work-dir", "./data/workspaces", "per-task persistent sandbox workspace directory")
	sandboxImage := flag.String("sandbox-image", "orbit-agent-sandbox:latest", "Docker image used for task steps")
	enterpriseDataDir := flag.String("enterprise-data-dir", "./data/enterprise", "tenant-scoped runtime control data")
	dshCommand := flag.String("dsh-command", "../orbit-dsh-runtime/node_modules/.bin/dsh-jsonrpc-agent", "official DSH JSON-RPC runtime executable")
	dshConfig := flag.String("dsh-config", "../orbit-dsh-runtime/runtime.cordis.yml", "DSH Cordis composition")
	dshProvider := flag.String("dsh-provider", firstNonEmpty(os.Getenv("DSH_PROVIDER"), "qwen"), "DSH model provider id")
	dshModel := flag.String("dsh-model", firstNonEmpty(os.Getenv("DSH_MODEL"), os.Getenv("QWEN_MODEL"), "qwen3.8-max"), "DSH model id")
	demoMode := flag.Bool("demo-mode", os.Getenv("ORBIT_DEMO_MODE") == "true", "inject deterministic demo runs and memory")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// 1. Wire dependencies
	pol := policy.NewDefault()
	gw := skill.NewGateway()
	gw.Register(skill.NewHTTPFetchSkill())
	cp := checkpoint.NewMemoryStore()
	writer := kernel.NewMemorySpanWriter()
	mem := memory.NewStore()

	svc := service.New(log, pol, gw, cp, writer, mem)
	taskStore, err := agenttask.NewStore(*dataDir)
	if err != nil {
		log.Error("task-store.init", "error", err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var enterpriseStore enterprise.Repository
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		postgresEnterprise, err := enterprise.NewPostgresRepository(ctx, databaseURL)
		if err != nil {
			log.Error("enterprise-store.postgres", "error", err)
			os.Exit(1)
		}
		defer postgresEnterprise.Close()
		enterpriseStore = postgresEnterprise
		log.Info("enterprise-store.ready", "driver", "postgres")
	} else {
		localEnterprise, err := enterprise.NewStore(*enterpriseDataDir)
		if err != nil {
			log.Error("enterprise-store.init", "error", err)
			os.Exit(1)
		}
		enterpriseStore = localEnterprise
	}
	var identityStore auth.Repository
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		postgresAuth, err := auth.NewPostgresStore(ctx, databaseURL)
		if err != nil {
			log.Error("auth-store.postgres", "error", err)
			os.Exit(1)
		}
		defer postgresAuth.Close()
		identityStore = postgresAuth
	} else {
		localAuth, err := auth.NewStore(*enterpriseDataDir)
		if err != nil {
			log.Error("auth-store.init", "error", err)
			os.Exit(1)
		}
		identityStore = localAuth
	}
	masterKey, err := credential.ParseMasterKey(os.Getenv("ORBIT_CREDENTIAL_MASTER_KEY"))
	if err != nil {
		log.Error("credential-store.master-key", "error", err)
		os.Exit(1)
	}
	var credentialStore *credential.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		credentialStore, err = credential.NewPostgresStore(ctx, databaseURL, masterKey)
	} else {
		credentialStore, err = credential.NewStore(filepath.Join(*enterpriseDataDir, "credentials"), masterKey)
	}
	if err != nil {
		log.Error("credential-store.init", "error", err)
		os.Exit(1)
	}
	defer credentialStore.Close()
	if os.Getenv("ORBIT_DATABASE_URL") != "" {
		if legacy, legacyErr := credential.NewStore(filepath.Join(*enterpriseDataDir, "credentials"), masterKey); legacyErr == nil {
			if tenants, listErr := enterpriseStore.ListTenants(); listErr == nil {
				for _, tenant := range tenants {
					if items, e := legacy.List(tenant.ID); e == nil {
						for _, item := range items {
							if _, e := credentialStore.Resolve(tenant.ID, item.Provider); errors.Is(e, credential.ErrNotFound) {
								if secret, e := legacy.Resolve(tenant.ID, item.Provider); e == nil {
									_, e = credentialStore.Upsert(tenant.ID, credential.UpsertRequest{Provider: item.Provider, APIKey: secret.APIKey, BaseURL: secret.BaseURL, Model: secret.Model, Label: secret.Label})
									if e == nil {
										log.Info("credential imported", "tenant", tenant.ID, "provider", item.Provider)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	var workStore work.Repository
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		postgresStore, err := work.NewPostgresRepository(ctx, databaseURL)
		if err != nil {
			log.Error("work-store.postgres", "error", err)
			os.Exit(1)
		}
		defer postgresStore.Close()
		workStore = postgresStore
		log.Info("work-store.ready", "driver", "postgres")
	} else {
		localStore, err := work.NewStore(*enterpriseDataDir)
		if err != nil {
			log.Error("work-store.init", "error", err)
			os.Exit(1)
		}
		workStore = localStore
		log.Warn("work-store.local", "note", "development/test mode only")
	}
	workManager := work.NewManager(workStore, filepath.Join(*enterpriseDataDir, "artifacts"))
	var artifactStore artifactstore.Store = &artifactstore.Local{Root: filepath.Join(*enterpriseDataDir, "artifacts")}
	if endpoint := os.Getenv("ORBIT_OBJECT_ENDPOINT"); endpoint != "" {
		minioStore, err := artifactstore.NewMinIO(ctx, endpoint, firstNonEmpty(os.Getenv("ORBIT_OBJECT_BUCKET"), "orbit-artifacts"), os.Getenv("ORBIT_OBJECT_ACCESS_KEY"), os.Getenv("ORBIT_OBJECT_SECRET_KEY"))
		if err != nil {
			log.Error("artifact-store.minio", "error", err)
			os.Exit(1)
		}
		artifactStore = minioStore
		log.Info("artifact-store.ready", "driver", artifactStore.Backend())
	}
	workManager.UseArtifactStore(artifactStore)
	workspaceService, err := workspace.New(ctx, os.Getenv("ORBIT_DATABASE_URL"), artifactStore)
	if err != nil {
		log.Error("workspace-store.init", "error", err)
		os.Exit(1)
	}
	defer workspaceService.Close()
	workManager.UseResourceReader(workspaceService)
	var skillRegistry *registry.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		skillRegistry, err = registry.NewPostgresStore(ctx, databaseURL, masterKey)
	} else {
		skillRegistry, err = registry.NewStore(*enterpriseDataDir, masterKey)
	}
	if err != nil {
		log.Error("skill-registry.init", "error", err)
		os.Exit(1)
	}
	defer skillRegistry.Close()
	var organizationStore *organization.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		organizationStore, err = organization.NewPostgresStore(ctx, databaseURL)
	} else {
		organizationStore, err = organization.NewStore(*enterpriseDataDir)
	}
	if err != nil {
		log.Error("organization-store.init", "error", err)
		os.Exit(1)
	}
	defer organizationStore.Close()
	if os.Getenv("ORBIT_DATABASE_URL") != "" {
		if legacy, e := organization.NewStore(*enterpriseDataDir); e == nil {
			if tenants, e := enterpriseStore.ListTenants(); e == nil {
				for _, tenant := range tenants {
					if imported, e := organizationStore.ImportTenant(legacy, tenant.ID); e == nil && imported {
						log.Info("organization imported", "tenant", tenant.ID)
					}
				}
			}
		}
	}
	var governanceStore *governance.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		governanceStore, err = governance.New(ctx, databaseURL)
		if err != nil {
			log.Error("governance-store.init", "error", err)
			os.Exit(1)
		}
		defer governanceStore.Close()
		workManager.UseGovernance(governanceStore)
	}
	var businessStore *business.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		businessStore, err = business.New(ctx, databaseURL)
		if err != nil {
			log.Error("business-store.init", "error", err)
			os.Exit(1)
		}
		defer businessStore.Close()
	}
	var requirementStore *requirement.Store
	var teamMemoryStore *teammemory.Store
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		requirementStore, err = requirement.New(ctx, databaseURL)
		if err != nil {
			log.Error("requirement-store.init", "error", err)
			os.Exit(1)
		}
		defer requirementStore.Close()
		teamMemoryStore, err = teammemory.New(ctx, databaseURL)
		if err != nil {
			log.Error("team-memory-store.init", "error", err)
			os.Exit(1)
		}
		defer teamMemoryStore.Close()
	}
	bootstrapAPIKey := firstNonEmpty(os.Getenv("ORBIT_BOOTSTRAP_QWEN_API_KEY"), os.Getenv("QWEN_API_KEY"))
	if bootstrapAPIKey != "" {
		if _, err := credentialStore.Resolve("tenant_demo", "qwen"); errors.Is(err, credential.ErrNotFound) {
			if _, err := credentialStore.Upsert("tenant_demo", credential.UpsertRequest{
				Provider: "qwen", APIKey: bootstrapAPIKey, BaseURL: os.Getenv("QWEN_BASE_URL"),
				Model: firstNonEmpty(os.Getenv("QWEN_MODEL"), *dshModel), Label: "Qwen Production",
			}); err != nil {
				log.Error("credential-store.bootstrap", "error", err)
				os.Exit(1)
			}
			log.Info("credential-store.bootstrap", "provider", "qwen", "tenant", "tenant_demo")
		} else if err != nil {
			log.Error("credential-store.resolve", "error", err)
			os.Exit(1)
		}
	}
	_ = os.Unsetenv("ORBIT_BOOTSTRAP_QWEN_API_KEY")
	_ = os.Unsetenv("QWEN_API_KEY")

	planner := agenttask.NewManagedQwenPlanner(func(ctx context.Context) (agenttask.ManagedQwenCredential, error) {
		tenantID := agenttask.TenantIDFromContext(ctx)
		if tenantID == "" {
			tenantID = "tenant_demo"
		}
		secret, err := credentialStore.Resolve(tenantID, "qwen")
		if errors.Is(err, credential.ErrNotFound) {
			return agenttask.ManagedQwenCredential{}, fmt.Errorf("%s/qwen credential is not configured", tenantID)
		}
		if err != nil {
			return agenttask.ManagedQwenCredential{}, err
		}
		return agenttask.ManagedQwenCredential{BaseURL: secret.BaseURL, APIKey: secret.APIKey, Model: secret.Model}, nil
	})
	log.Info("qwen-planner.ready", "credential_source", "resolved per authenticated tenant")
	taskManager := agenttask.NewManagerWithPlanner(taskStore, &agenttask.DockerExecutor{Image: *sandboxImage, WorkRoot: *workDir}, planner)
	var runtimeEngine enterprise.Runtime = enterprise.NewRuntimePool(ctx, enterprise.RuntimeConfig{
		Command: *dshCommand, ConfigPath: *dshConfig, Provider: *dshProvider, Model: *dshModel,
		DataRoot: *enterpriseDataDir,
		ResolveCredential: func(tenantID, provider string) (enterprise.RuntimeCredential, error) {
			secret, err := credentialStore.Resolve(tenantID, provider)
			if errors.Is(err, credential.ErrNotFound) {
				return enterprise.RuntimeCredential{}, fmt.Errorf("%s credential is not configured for this tenant", provider)
			}
			if err != nil {
				return enterprise.RuntimeCredential{}, err
			}
			return enterprise.RuntimeCredential{APIKey: secret.APIKey, BaseURL: secret.BaseURL, Model: secret.Model}, nil
		},
	})
	if remoteURL := strings.TrimSpace(os.Getenv("ORBIT_DSH_REMOTE_URL")); remoteURL != "" {
		remote, err := enterprise.NewRemoteRuntime(remoteURL, os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"))
		if err != nil {
			log.Error("runtime-remote.init", "error", err)
			os.Exit(1)
		}
		runtimeEngine = remote
		log.Info("runtime-engine.ready", "driver", "remote", "url", remoteURL)
	}
	control := enterprise.NewControllerWithCredentials(enterpriseStore, runtimeEngine, credentialStore, *dshProvider, *dshModel)
	if requirementStore != nil {
		requirement.NewTurnWorker(requirementStore, control, log).Start(ctx)
		log.Info("requirement-turn-worker.ready")
	}

	// 2. Demo data is explicit and never injected by a production start.
	if *demoMode {
		seedSampleRuns(log, svc)
		seedInFlightRun(log, writer, "agent_mori")
		seedSampleMemory(log, mem)
	}

	// 3. Build API + start server
	taskManager.Start(ctx)
	executionMode := firstNonEmpty(os.Getenv("ORBIT_EXECUTION_MODE"), "all")
	if executionMode != "api" {
		workManager.Start(ctx)
	}
	pluginBroker := pluginbroker.New(skillRegistry, workspaceService, organizationStore)
	apiSrv := api.NewEnterpriseServer(svc, log, taskManager, control, identityStore).EnablePlatform(workStore, workManager, skillRegistry, organizationStore).EnableWorkspace(workspaceService).EnableDSHBroker(pluginBroker, os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"))
	runtimeRegistry := runtimeadapter.NewRegistry()
	if err := runtimeRegistry.Register(runtimeadapter.DSH{Control: control}); err != nil {
		log.Error("runtime-registry.dsh", "error", err)
		os.Exit(1)
	}
	if remoteURL := strings.TrimSpace(os.Getenv("ORBIT_CODEX_REMOTE_URL")); remoteURL != "" {
		codexRuntime, err := codexapp.NewRemote(remoteURL, os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"))
		if err != nil {
			log.Error("codex-runtime.init", "error", err)
			os.Exit(1)
		}
		apiSrv.EnableCodex(codexRuntime)
		if err := runtimeRegistry.Register(runtimeadapter.Codex{Runtime: codexRuntime}); err != nil {
			log.Error("runtime-registry.codex", "error", err)
			os.Exit(1)
		}
		log.Info("codex-runtime.ready", "driver", "app-server", "url", remoteURL)
	} else {
		_ = runtimeRegistry.Register(runtimeadapter.Unavailable{Info: runtimeadapter.Descriptor{ID: runtimeadapter.EngineCodex, DisplayName: "Codex", State: runtimeadapter.StateUnconfigured, Capabilities: runtimeadapter.Capabilities{Planning: true, Coding: true, ToolUse: true, FileWrite: true, Shell: true, Resume: true, Streaming: true, NativeApproval: true}, LastError: "ORBIT_CODEX_REMOTE_URL is not configured"}})
	}
	if remoteURL := strings.TrimSpace(os.Getenv("ORBIT_CLAUDE_CODE_REMOTE_URL")); remoteURL != "" {
		claudeRuntime, err := runtimeadapter.NewRemote(runtimeadapter.EngineClaudeCode, "Claude Code", remoteURL, os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"), runtimeadapter.Capabilities{Planning: true, Coding: true, ToolUse: true, FileWrite: true, Shell: true, Resume: true, Streaming: true, NativeApproval: true})
		if err != nil {
			log.Error("runtime-registry.claude-code", "error", err)
			os.Exit(1)
		}
		_ = runtimeRegistry.Register(claudeRuntime)
	} else {
		_ = runtimeRegistry.Register(runtimeadapter.Unavailable{Info: runtimeadapter.Descriptor{ID: runtimeadapter.EngineClaudeCode, DisplayName: "Claude Code", State: runtimeadapter.StateUnconfigured, Capabilities: runtimeadapter.Capabilities{Planning: true, Coding: true, ToolUse: true, FileWrite: true, Shell: true, Resume: true, Streaming: true, NativeApproval: true}, LastError: "ORBIT_CLAUDE_CODE_REMOTE_URL is not configured"}})
	}
	apiSrv.EnableRuntimeRegistry(runtimeRegistry)
	if governanceStore != nil {
		apiSrv.EnableGovernance(governanceStore)
	}
	if businessStore != nil {
		apiSrv.EnableBusiness(businessStore)
	}
	if requirementStore != nil {
		apiSrv.EnableRequirements(requirementStore)
	}
	if teamMemoryStore != nil {
		apiSrv.EnableTeamMemory(teamMemoryStore)
	}
	apiSrv.EnableArtifactStore(artifactStore)
	if executionMode == "api" {
		apiSrv.DisableInlineWorkExecution()
	}
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Coding turns are synchronous in the personal Mac MVP. Keep this above
		// the Codex App Server's 30-minute execution deadline.
		WriteTimeout: 32 * time.Minute,
		IdleTimeout:  60 * time.Second,
	}

	// 4. Background sweeper: every hour, scan for memory records whose
	// 14-day grace period has elapsed and atomically commit them to erased.
	// Phase 0: 1h cadence is fine (records are not persisted, restart
	// re-seeds). Phase 1: tighten to 1m and persist state.
	go runSweeper(ctx, log, mem, time.Hour)

	go func() {
		log.Info("runtime-server.listening", "addr", *addr)
		fmt.Fprintf(os.Stderr, "✓ Orbit Runtime API listening on %s\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/health\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/runs\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/runs/{id}\n", *addr)
		fmt.Fprintf(os.Stderr, "  POST %s/api/runs\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/skills\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/agents\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/agents/{id}\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/agents/{id}/memory\n", *addr)
		fmt.Fprintf(os.Stderr, "  POST %s/api/agents/{id}/memory\n", *addr)
		fmt.Fprintf(os.Stderr, "  GET  %s/api/tasks\n", *addr)
		fmt.Fprintf(os.Stderr, "  POST %s/api/tasks\n", *addr)
		fmt.Fprintf(os.Stderr, "  POST %s/api/tasks/{id}/pause|resume\n", *addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("runtime-server.failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("runtime-server.shutdown")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = control.Close(shutdownCtx)
	_ = httpSrv.Shutdown(shutdownCtx)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// seedInFlightRun writes ONE non-terminal root span directly via the writer.
// This is the only span that is genuinely in flight at boot — without it the
// InProgress bucket would be permanently empty, and the run-stats UI would
// permanently show "0 in_progress", which is a lie. StartedAt is set 5
// seconds in the past so the "in flight for ~5s" indicator looks real.
func seedInFlightRun(log *slog.Logger, w *kernel.MemorySpanWriter, agentID string) {
	in, err := json.Marshal(map[string]any{
		"actor":   map[string]string{"agent_id": agentID},
		"context": map[string]string{"tenant_id": "tenant_demo"},
	})
	if err != nil {
		log.Warn("seed.inflight.marshal", "error", err)
		return
	}
	sp := &span.Span{
		ID:        "sp_inflight_" + agentID,
		RunID:     "run_inflight_" + agentID,
		Kind:      "intent",
		State:     span.StateToolExecuting,
		Input:     in,
		StartedAt: time.Now().UTC().Add(-5 * time.Second),
	}
	if err := w.Write(context.Background(), sp); err != nil {
		log.Warn("seed.inflight.write", "error", err)
		return
	}
	log.Info("seed.inflight.complete", "agent", agentID, "state", sp.State, "started_at", sp.StartedAt)
}

// runSweeper ticks every `interval` and commits expired memory records.
// Stops when ctx is cancelled.
func runSweeper(ctx context.Context, log *slog.Logger, mem *memory.Store, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			n := mem.Sweep(ctx, now)
			if n > 0 {
				log.Info("memory.sweep", "erased", n, "at", now.Format(time.RFC3339))
			}
		}
	}
}

// seedSampleRuns runs a few demo intents so /api/runs is non-empty on first load.
// All seeds are deterministic (their inputs are inline).
func seedSampleRuns(log *slog.Logger, svc *service.Service) {
	seeds := []struct {
		intentJSON  string
		autoApprove bool
		note        string
	}{
		{
			autoApprove: true,
			intentJSON: `{
				"intent_id":"i_000000000000000000000000A0",
				"kind":"tool_invocation",
				"actor":{"agent_id":"agent_mori","agent_version":"v0.4"},
				"target":{"kind":"tool_invocation","tool":"http.fetch","input":{"url":"https://example.com","method":"GET"}},
				"context":{"run_id":"run_01J4K2_06","workspace_id":"ws_demo","tenant_id":"tenant_demo"},
				"constraints":{"read_only":true,"credential_ttl_s":60,"max_calls":1,"non_transferable":true},
				"explain":{"rationale":"Mori hello-world run: fetch example.com to verify the full state machine path","confidence":1.0}
			}`,
		},
		{
			autoApprove: true,
			intentJSON: `{
				"intent_id":"i_000000000000000000000000A1",
				"kind":"tool_invocation",
				"actor":{"agent_id":"agent_sage","agent_version":"v0.3"},
				"target":{"kind":"tool_invocation","tool":"http.fetch","input":{"url":"https://example.org","method":"GET"}},
				"context":{"run_id":"run_01J4K1","workspace_id":"ws_demo","tenant_id":"tenant_demo"},
				"constraints":{"read_only":true,"credential_ttl_s":60,"max_calls":1,"non_transferable":true},
				"explain":{"rationale":"Sage content audit run","confidence":0.95}
			}`,
		},
		{
			autoApprove: false,
			intentJSON: `{
				"intent_id":"i_000000000000000000000000A2",
				"kind":"data_query",
				"actor":{"agent_id":"agent_mori","agent_version":"v0.4"},
				"target":{"kind":"data_query","datasource":"warehouse_prod","query":"SELECT count(*) FROM funnel","params":{}},
				"context":{"run_id":"run_01J4K0","workspace_id":"ws_demo","tenant_id":"tenant_demo"},
				"constraints":{"read_only":true,"credential_ttl_s":900,"max_calls":1,"non_transferable":true,"field_whitelist":["count","channel"]},
				"explain":{"rationale":"Mori asking for funnel count - needs human approval per default policy","confidence":0.9}
			}`,
		},
	}

	for _, s := range seeds {
		in, err := intent.Validate([]byte(s.intentJSON))
		if err != nil {
			log.Warn("seed.invalid", "note", s.note, "error", err)
			continue
		}
		_, err = svc.Run(context.Background(), in, s.autoApprove)
		if err != nil {
			log.Info("seed.run_failed", "run_id", in.Context.RunID, "error", err)
			continue
		}
		log.Info("seed.run_complete", "run_id", in.Context.RunID)
	}
}

// seedSampleMemory plants a small, distinct set of records for each agent so
// the Agent > Memory tab has content on first load. The records are written
// by the agent itself (i.e. seeded with AgentID stamped in) — in production
// this would come from the LLM self-summarization pipeline.
//
// The two agents receive DIFFERENT records. The cross-agent isolation test
// (todo #8) depends on this asymmetry.
func seedSampleMemory(log *slog.Logger, mem *memory.Store) {
	now := time.Now().UTC()

	moriRecords := []*memory.Record{
		{
			TenantID:  "tenant_demo",
			AgentID:   "agent_mori",
			Content:   "Mori 用户画像标签 '重决策者' 累计触发 4 次，与 audit-friendly persona 一致。",
			SourceRun: "run_01J4K2_06",
			State:     memory.StateActive,
			CreatedAt: now.Add(-72 * time.Hour),
		},
		{
			TenantID:  "tenant_demo",
			AgentID:   "agent_mori",
			Content:   "funnel 全表 count 查询首次出现：3 周内 4 次，建议在下个策略周期加入 read_only+max_calls=1 的预检。",
			SourceRun: "run_01J4K0",
			State:     memory.StateReview,
			CreatedAt: now.Add(-24 * time.Hour),
		},
		{
			TenantID:  "tenant_demo",
			AgentID:   "agent_mori",
			Content:   "客户反馈：Mori 建议追加'再确认一步'交互。已压缩归档。",
			SourceRun: "run_01J4K0",
			State:     memory.StateCompressed,
			CreatedAt: now.Add(-240 * time.Hour),
		},
	}

	sageRecords := []*memory.Record{
		{
			TenantID:  "tenant_demo",
			AgentID:   "agent_sage",
			Content:   "Sage 月度对账：差异 < 0.01% 的 run 归类为 reconciliation-noise，无需触发人工。",
			SourceRun: "run_01J4K1",
			State:     memory.StateActive,
			CreatedAt: now.Add(-48 * time.Hour),
		},
		{
			TenantID:  "tenant_demo",
			AgentID:   "agent_sage",
			Content:   "外汇敞口查询连续 3 天命中同一汇率源，cache hit rate 92%。",
			SourceRun: "run_01J4K1",
			State:     memory.StateActive,
			CreatedAt: now.Add(-12 * time.Hour),
		},
		{
			TenantID:  "tenant_demo",
			AgentID:   "agent_sage",
			Content:   "Sage 早期 v0.1 的过拟合样本：贷款额度预测离群率 18%。已擦除。",
			SourceRun: "run_archive_017",
			State:     memory.StateExpired,
			CreatedAt: now.Add(-720 * time.Hour),
		},
	}

	for _, r := range moriRecords {
		if err := mem.Write(context.Background(), r); err != nil {
			log.Warn("seed.memory_failed", "agent", r.AgentID, "error", err)
		}
	}
	for _, r := range sageRecords {
		if err := mem.Write(context.Background(), r); err != nil {
			log.Warn("seed.memory_failed", "agent", r.AgentID, "error", err)
		}
	}
	log.Info("seed.memory_complete", "mori", len(moriRecords), "sage", len(sageRecords))
}
