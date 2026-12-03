package agenttask

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type Manager struct {
	store   *Store
	exec    Executor
	planner Planner
	wake    chan struct{}
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
	ctx     context.Context
}

func NewManager(store *Store, executor Executor) *Manager {
	return &Manager{store: store, exec: executor, wake: make(chan struct{}, 1), cancels: map[string]context.CancelFunc{}}
}

func NewManagerWithPlanner(store *Store, executor Executor, planner Planner) *Manager {
	m := NewManager(store, executor)
	m.planner = planner
	return m
}

func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	go m.loop(ctx)
	if tasks, err := m.store.List(); err == nil {
		for _, task := range tasks {
			if task.State == StatePlanning && m.planner != nil {
				go m.plan(task.ID, task.Prompt)
			}
		}
	}
	m.signal()
}
func (m *Manager) Create(ctx context.Context, req CreateRequest) (*Task, error) {
	if len(cleanSteps(req.Steps)) == 0 && len(planPrompt(req.Prompt)) == 0 && m.planner != nil {
		task, err := m.store.CreatePlanning(req.Prompt, m.planner.Name(), req.TenantID)
		if err != nil {
			return nil, err
		}
		go m.plan(task.ID, task.Prompt)
		return task, nil
	}
	t, err := m.store.Create(req)
	if err == nil {
		m.signal()
	}
	return t, err
}

func (m *Manager) plan(taskID, prompt string) {
	m.mu.Lock()
	ctx := m.ctx
	m.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if task, err := m.store.Get(taskID); err == nil {
		ctx = WithTenantID(ctx, task.TenantID)
	}
	steps, err := m.planner.Plan(ctx, prompt)
	if err != nil {
		_, _ = m.store.Update(taskID, func(t *Task) error {
			if t.State != StatePlanning {
				return errors.New("task is no longer planning")
			}
			t.State = StateFailed
			t.Error = fmt.Sprintf("plan prompt: %v", err)
			return nil
		})
		return
	}
	_, err = m.store.Update(taskID, func(t *Task) error {
		if t.State != StatePlanning {
			return errors.New("task is no longer planning")
		}
		t.Steps = make([]Step, 0, len(steps))
		for i, command := range steps {
			t.Steps = append(t.Steps, Step{Index: i + 1, Command: command, State: StepPending})
		}
		t.State = StateQueued
		return nil
	})
	if err == nil {
		m.signal()
	}
}
func (m *Manager) Get(id string) (*Task, error) { return m.store.Get(id) }
func (m *Manager) List() ([]*Task, error)       { return m.store.List() }

func (m *Manager) Pause(id string) (*Task, error) {
	t, err := m.store.Update(id, func(t *Task) error {
		if t.State == StateCompleted {
			return errors.New("completed task cannot be paused")
		}
		t.State = StatePaused
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	cancel := m.cancels[id]
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return t, nil
}

func (m *Manager) Resume(id string) (*Task, error) {
	replan := false
	t, err := m.store.Update(id, func(t *Task) error {
		if t.State == StateCompleted {
			return errors.New("completed task cannot be resumed")
		}
		if t.State == StateRunning {
			return nil
		}
		if len(t.Steps) == 0 && m.planner != nil {
			t.State, t.Error = StatePlanning, ""
			replan = true
			return nil
		}
		t.State, t.Error = StateQueued, ""
		for i := range t.Steps {
			if t.Steps[i].State == StepRunning || t.Steps[i].State == StepFailed {
				t.Steps[i].State = StepPending
				t.Steps[i].Error = ""
				t.Steps[i].StartedAt, t.Steps[i].FinishedAt = nil, nil
			}
		}
		return nil
	})
	if err == nil && replan {
		go m.plan(t.ID, t.Prompt)
	} else if err == nil {
		m.signal()
	}
	return t, err
}

func (m *Manager) loop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-ticker.C:
		}
		for {
			t := m.nextQueued()
			if t == nil {
				break
			}
			m.run(ctx, t.ID)
		}
	}
}

func (m *Manager) nextQueued() *Task {
	tasks, err := m.store.List()
	if err != nil {
		return nil
	}
	for i := len(tasks) - 1; i >= 0; i-- {
		if tasks[i].State == StateQueued {
			return tasks[i]
		}
	}
	return nil
}

func (m *Manager) run(parent context.Context, id string) {
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.cancels[id] = cancel
	m.mu.Unlock()
	defer func() { cancel(); m.mu.Lock(); delete(m.cancels, id); m.mu.Unlock() }()
	_, err := m.store.Update(id, func(t *Task) error {
		if t.State != StateQueued {
			return errors.New("not queued")
		}
		t.State = StateRunning
		return nil
	})
	if err != nil {
		return
	}

	for {
		t, err := m.store.Get(id)
		if err != nil || t.State != StateRunning {
			return
		}
		idx := -1
		for i := range t.Steps {
			if t.Steps[i].State == StepPending {
				idx = i
				break
			}
		}
		if idx < 0 {
			_, _ = m.store.Update(id, func(t *Task) error { t.State = StateCompleted; return nil })
			return
		}
		now := time.Now().UTC()
		_, err = m.store.Update(id, func(t *Task) error { t.Steps[idx].State = StepRunning; t.Steps[idx].StartedAt = &now; return nil })
		if err != nil {
			return
		}
		result, runErr := m.exec.Execute(ctx, id, idx+1, t.Steps[idx].Command)
		if ctx.Err() != nil {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = m.exec.Cleanup(cleanupCtx, id, idx+1)
			cleanupCancel()
			_, _ = m.store.Update(id, func(t *Task) error {
				if t.State == StatePaused {
					t.Steps[idx].State = StepPending
					t.Steps[idx].StartedAt = nil
				}
				return nil
			})
			return
		}
		finished := time.Now().UTC()
		_, _ = m.store.Update(id, func(t *Task) error {
			s := &t.Steps[idx]
			s.Output, s.ExitCode, s.FinishedAt = result.Output, result.ExitCode, &finished
			if runErr != nil {
				s.State, s.Error = StepFailed, runErr.Error()
				t.State, t.Error = StateFailed, fmt.Sprintf("step %d: %v", idx+1, runErr)
			} else {
				s.State = StepCompleted
			}
			return nil
		})
		if runErr != nil {
			return
		}
	}
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
