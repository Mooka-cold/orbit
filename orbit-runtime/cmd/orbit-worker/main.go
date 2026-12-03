package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"orbit-runtime/internal/artifactstore"
	"orbit-runtime/internal/governance"
	"orbit-runtime/internal/work"
	"orbit-runtime/internal/workspace"
)

func main() {
	enterpriseRoot := flag.String("enterprise-data-dir", "./.orbit-enterprise", "shared Orbit enterprise data directory")
	artifactRoot := flag.String("artifact-dir", "./.orbit-enterprise/artifacts", "shared artifact staging directory")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var store work.Repository
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		postgresStore, err := work.NewPostgresRepository(ctx, databaseURL)
		if err != nil {
			logger.Error("open postgres repository", "error", err)
			os.Exit(1)
		}
		defer postgresStore.Close()
		store = postgresStore
	} else {
		localStore, err := work.NewStore(*enterpriseRoot)
		if err != nil {
			logger.Error("open local repository", "error", err)
			os.Exit(1)
		}
		store = localStore
	}
	manager := work.NewManager(store, *artifactRoot)
	var blob artifactstore.Store = &artifactstore.Local{Root: *artifactRoot}
	if endpoint := os.Getenv("ORBIT_OBJECT_ENDPOINT"); endpoint != "" {
		bucket := os.Getenv("ORBIT_OBJECT_BUCKET")
		if bucket == "" {
			bucket = "orbit-artifacts"
		}
		minioStore, err := artifactstore.NewMinIO(ctx, endpoint, bucket, os.Getenv("ORBIT_OBJECT_ACCESS_KEY"), os.Getenv("ORBIT_OBJECT_SECRET_KEY"))
		if err != nil {
			logger.Error("open minio artifact store", "error", err)
			os.Exit(1)
		}
		manager.UseArtifactStore(minioStore)
		blob = minioStore
	}
	workspaceService, err := workspace.New(ctx, os.Getenv("ORBIT_DATABASE_URL"), blob)
	if err != nil {
		logger.Error("open workspace store", "error", err)
		os.Exit(1)
	}
	defer workspaceService.Close()
	manager.UseResourceReader(workspaceService)
	if databaseURL := os.Getenv("ORBIT_DATABASE_URL"); databaseURL != "" {
		governanceStore, err := governance.New(ctx, databaseURL)
		if err != nil {
			logger.Error("open governance store", "error", err)
			os.Exit(1)
		}
		defer governanceStore.Close()
		manager.UseGovernance(governanceStore)
	}
	if controlURL := os.Getenv("ORBIT_CONTROL_INTERNAL_URL"); controlURL != "" {
		executor, err := work.NewRemoteAgentExecutor(controlURL, os.Getenv("ORBIT_RUNTIME_INTERNAL_TOKEN"))
		if err != nil {
			logger.Error("open DSH agent executor", "error", err)
			os.Exit(1)
		}
		manager.UseAgentExecutor(executor)
	}
	manager.Start(ctx)
	logger.Info("orbit execution worker started", "repository", *enterpriseRoot)
	<-ctx.Done()
	logger.Info("orbit execution worker stopped")
}
