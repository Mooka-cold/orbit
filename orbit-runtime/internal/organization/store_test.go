package organization

import "testing"

func TestTenantIsolationDelegationLimitAndMessageIdempotency(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	department, _ := store.CreateDepartment("tenant_a", "经营中心")
	position, err := store.CreatePosition("tenant_a", Position{Name: "分析师", DepartmentID: department.ID})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent("tenant_a", AgentProfile{Name: "分析 Agent", PositionID: position.ID})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := store.Snapshot("tenant_b")
	if len(other.Agents) != 0 || len(other.Positions) != 0 {
		t.Fatal("organization records leaked across tenants")
	}
	parent := ""
	for depth := 0; depth < 4; depth++ {
		a, err := store.CreateAssignment("tenant_a", Assignment{WorkRunID: "run_1", AgentID: agent.ID, ParentAssignmentID: parent})
		if depth < 4 && err != nil {
			t.Fatalf("depth %d: %v", depth, err)
		}
		parent = a.ID
	}
	if _, err := store.CreateAssignment("tenant_a", Assignment{WorkRunID: "run_1", AgentID: agent.ID, ParentAssignmentID: parent}); err == nil {
		t.Fatal("delegation deeper than three must be rejected")
	}
	thread, err := store.CreateThread("tenant_a", Thread{WorkRunID: "run_1", ParticipantAgentIDs: []string{agent.ID}})
	if err != nil {
		t.Fatal(err)
	}
	message := Message{Type: "progress.updated", SenderAgentID: agent.ID, Content: "完成数据校验", IdempotencyKey: "update-1"}
	first, _ := store.AppendMessage("tenant_a", thread.ID, message)
	second, _ := store.AppendMessage("tenant_a", thread.ID, message)
	if first.ID != second.ID {
		t.Fatal("duplicate collaboration event was not deduplicated")
	}
}

func TestAgentTagsDriveDefaultsWithoutLockingRuntimeChoice(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent("tenant_a", AgentProfile{Name: "Orbit Dev", Tags: []string{"ORBIT_DEV_AGENT", "backend", "backend"}})
	if err != nil {
		t.Fatal(err)
	}
	if agent.PositionID != "" || agent.Engine != "codex" {
		t.Fatalf("agent = %+v", agent)
	}
	if agent.Model != "local Codex" {
		t.Fatalf("development model = %q", agent.Model)
	}
	updatedRuntime, err := store.UpdateAgent("tenant_a", agent.ID, AgentProfile{Engine: "claude-code", FallbackEngines: []string{"codex"}})
	if err != nil || updatedRuntime.Engine != "claude-code" || len(updatedRuntime.FallbackEngines) != 1 || updatedRuntime.FallbackEngines[0] != "codex" {
		t.Fatalf("development runtime policy was not updated: %+v, %v", updatedRuntime, err)
	}
	if len(agent.Tags) != 2 || agent.Tags[0] != "backend" || agent.Tags[1] != "orbit_dev_agent" {
		t.Fatalf("tags = %#v", agent.Tags)
	}
	found, err := store.FindAgents("tenant_a", "orbit_dev_agent")
	if err != nil || len(found) != 1 || found[0].ID != agent.ID {
		t.Fatalf("find = %#v, %v", found, err)
	}
	updated, err := store.UpdateAgent("tenant_a", agent.ID, AgentProfile{Tags: []string{"orbit_test_agent", "regression"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Tags) != 2 || updated.Tags[0] != "orbit_test_agent" {
		t.Fatalf("updated tags = %#v", updated.Tags)
	}
	if _, err := store.CreateAgent("tenant_a", AgentProfile{Name: "Bad", Tags: []string{"not valid"}}); err == nil {
		t.Fatal("invalid tag accepted")
	}
}
