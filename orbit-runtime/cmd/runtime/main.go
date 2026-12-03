// Command runtime is the Orbit Runtime entry point.
//
// Usage:
//
//	go run ./cmd/runtime --intent examples/hello.intent.json [--auto-approve]
//
// Phase 0: drives a single Run through the kernel state machine and prints
// the final trace. No persistence beyond process lifetime.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"orbit-runtime/internal/checkpoint"
	"orbit-runtime/internal/intent"
	"orbit-runtime/internal/kernel"
	"orbit-runtime/internal/policy"
	"orbit-runtime/internal/skill"
)

func main() {
	var (
		intentPath  = flag.String("intent", "", "path to intent JSON file (required)")
		autoApprove = flag.Bool("auto-approve", false, "auto-approve require_approval decisions (Phase 0 only)")
		verbose     = flag.Bool("v", false, "verbose logging")
	)
	flag.Parse()

	if strings.TrimSpace(*intentPath) == "" {
		fmt.Fprintln(os.Stderr, "error: --intent is required")
		flag.Usage()
		os.Exit(2)
	}

	logLevel := slog.LevelInfo
	if *verbose {
		logLevel = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel}))

	if err := run(log, *intentPath, *autoApprove); err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, intentPath string, autoApprove bool) error {
	// 1. Load + validate intent
	raw, err := os.ReadFile(intentPath)
	if err != nil {
		return fmt.Errorf("read intent: %w", err)
	}
	in, err := intent.Validate(raw)
	if err != nil {
		return fmt.Errorf("validate intent: %w", err)
	}
	log.Info("intent.validated",
		"intent_id", in.IntentID,
		"kind", in.Kind,
		"tool", in.TargetTool(),
		"run_id", in.Context.RunID,
	)

	// 2. Wire dependencies
	pol := policy.NewDefault()
	gw := skill.NewGateway()
	gw.Register(skill.NewHTTPFetchSkill())
	cp := checkpoint.NewMemoryStore()
	w := kernel.NewMemorySpanWriter()

	// 3. Build kernel
	k := kernel.New(log, pol, gw, cp, w, autoApprove)

	// 4. Drive
	ctx := context.Background()
	root, err := k.Run(ctx, in)
	if err != nil {
		log.Error("run.failed",
			"intent_id", in.IntentID,
			"final_state", root.State,
			"error", err.Error(),
		)
		// Still print the trace so the user can see where it failed
		printTrace(os.Stdout, w, in.Context.RunID)
		return err
	}

	log.Info("run.done",
		"intent_id", in.IntentID,
		"run_id", in.Context.RunID,
		"final_state", root.State,
		"latency_ms", derefInt(root.LatencyMS),
	)

	printTrace(os.Stdout, w, in.Context.RunID)
	return nil
}

func printTrace(w *os.File, spanWriter kernel.SpanWriter, runID string) {
	spans := spanWriter.(*kernel.MemorySpanWriter).All(context.Background(), runID)
	report := map[string]any{
		"run_id": runID,
		"spans":  spans,
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
