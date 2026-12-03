// orbit-resume-delivery is a trusted local administrator command. It uses the
// same Retry state machine as the authenticated API; it does not approve,
// rewrite evidence, reset budgets, impersonate users or expose a new endpoint.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"orbit-runtime/internal/work"
	"os"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	tenant := flag.String("tenant", "", "explicit tenant ID")
	runID := flag.String("run", "", "explicit failed delivery run ID")
	flag.Parse()
	if *tenant == "" || *runID == "" {
		return fmt.Errorf("both --tenant and --run are required")
	}
	repo, err := work.NewPostgresRepository(context.Background(), os.Getenv("ORBIT_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer repo.Close()
	current, err := repo.Run(*tenant, *runID)
	if err != nil {
		return err
	}
	var input struct {
		Schema string `json:"delivery_schema"`
	}
	if json.Unmarshal(current.Input, &input) != nil || input.Schema != "orbit.delivery/v1" || current.State != work.RunFailed {
		return fmt.Errorf("only explicitly failed team deliveries can be resumed")
	}
	resumed, err := work.NewManager(repo).Retry(context.Background(), *tenant, *runID)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"run_id": resumed.ID, "state": resumed.State, "action": "resume_failed_stage_with_existing_approval_and_budget_guards"})
}
