package agenttask

import (
	"context"
	"testing"
	"time"
)

type fakeExecutor struct{}

type fakePlanner struct{}

func (fakePlanner) Name() string { return "fake-model" }
func (fakePlanner) Plan(context.Context, string) ([]string, error) {
	time.Sleep(50 * time.Millisecond)
	return []string{"planned-one", "planned-two"}, nil
}

func (fakeExecutor) Execute(ctx context.Context, _ string, _ int, command string) (ExecuteResult, error) {
	return ExecuteResult{Output: command}, nil
}
func (fakeExecutor) Cleanup(context.Context, string, int) error { return nil }

func TestTaskRunsAllStepsAndPersists(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, fakeExecutor{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	task, err := m.Create(context.Background(), CreateRequest{Prompt: "demo", Steps: []string{"one", "two"}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := m.Get(task.ID)
		if got.State == StateCompleted {
			if got.Steps[0].Output != "one" || got.Steps[1].Output != "two" {
				t.Fatalf("bad output: %+v", got.Steps)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task did not complete")
}

func TestStoreRecoversRunningTask(t *testing.T) {
	dir := t.TempDir()
	store, _ := NewStore(dir)
	task, _ := store.Create(CreateRequest{Prompt: "RUN echo ok"})
	_, _ = store.Update(task.ID, func(t *Task) error { t.State = StateRunning; t.Steps[0].State = StepRunning; return nil })
	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := reopened.Get(task.ID)
	if got.State != StateQueued || got.Steps[0].State != StepPending {
		t.Fatalf("not recovered: %+v", got)
	}
}

func TestEmptyListSerializesAsArray(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if tasks == nil || len(tasks) != 0 {
		t.Fatalf("empty task list must be a non-nil empty slice, got %#v", tasks)
	}
}

func TestPlanningIsAsyncAndThenExecutes(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManagerWithPlanner(store, fakeExecutor{}, fakePlanner{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	started := time.Now()
	task, err := m.Create(context.Background(), CreateRequest{Prompt: "plan this"})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 40*time.Millisecond || task.State != StatePlanning || task.PlannedBy != "fake-model" {
		t.Fatalf("create must immediately return a planning task: %+v", task)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := m.Get(task.ID)
		if got.State == StateCompleted {
			if len(got.Steps) != 2 || got.Steps[1].Output != "planned-two" {
				t.Fatalf("bad planned task: %+v", got)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("planned task did not complete")
}
