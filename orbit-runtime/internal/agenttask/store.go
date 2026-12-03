package agenttask

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrNotFound = errors.New("task not found")

type Store struct {
	dir string
	mu  sync.Mutex
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create task data dir: %w", err)
	}
	s := &Store{dir: dir}
	if err := s.recoverInterrupted(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Create(req CreateRequest) (*Task, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	commands := cleanSteps(req.Steps)
	if len(commands) == 0 {
		commands = planPrompt(prompt)
	}
	if len(commands) == 0 {
		return nil, errors.New("no executable steps found; provide steps or use RUN <command> lines")
	}
	now := time.Now().UTC()
	plannedBy := req.plannedBy
	if plannedBy == "" {
		plannedBy = "explicit"
	}
	t := &Task{ID: newID(), TenantID: req.TenantID, Prompt: prompt, PlannedBy: plannedBy, State: StateQueued, CreatedAt: now, UpdatedAt: now}
	for i, command := range commands {
		t.Steps = append(t.Steps, Step{Index: i + 1, Command: command, State: StepPending})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.saveLocked(t); err != nil {
		return nil, err
	}
	return clone(t), nil
}

func (s *Store) CreatePlanning(prompt, plannedBy, tenantID string) (*Task, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	now := time.Now().UTC()
	t := &Task{ID: newID(), TenantID: tenantID, Prompt: prompt, PlannedBy: plannedBy, State: StatePlanning, Steps: make([]Step, 0), CreatedAt: now, UpdatedAt: now}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.saveLocked(t); err != nil {
		return nil, err
	}
	return clone(t), nil
}

// planPrompt is the MVP's deterministic planner. Each RUN line is one shell
// step. This keeps planning auditable and requires no external model/API key.
func planPrompt(prompt string) []string {
	var out []string
	for _, line := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= 4 && strings.EqualFold(line[:4], "RUN ") {
			out = append(out, strings.TrimSpace(line[4:]))
		}
	}
	return cleanSteps(out)
}

func cleanSteps(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *Store) Get(id string) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(id)
}

func (s *Store) List() ([]*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	out := make([]*Task, 0)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		t, err := s.loadPathLocked(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) Update(id string, fn func(*Task) error) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.loadLocked(id)
	if err != nil {
		return nil, err
	}
	if err := fn(t); err != nil {
		return nil, err
	}
	t.UpdatedAt = time.Now().UTC()
	if err := s.saveLocked(t); err != nil {
		return nil, err
	}
	return clone(t), nil
}

func (s *Store) loadLocked(id string) (*Task, error) {
	if id == "" || strings.ContainsAny(id, `/\\`) {
		return nil, ErrNotFound
	}
	return s.loadPathLocked(filepath.Join(s.dir, id+".json"))
}

func (s *Store) loadPathLocked(path string) (*Task, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var t Task
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return &t, nil
}

func (s *Store) saveLocked(t *Task) error {
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(s.dir, t.ID+".json")
	tmp, err := os.CreateTemp(s.dir, t.ID+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o640); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func (s *Store) recoverInterrupted() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		t, err := s.loadPathLocked(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			return err
		}
		if t.State != StateRunning {
			continue
		}
		t.State = StateQueued
		t.Error = ""
		for i := range t.Steps {
			if t.Steps[i].State == StepRunning {
				t.Steps[i].State = StepPending
				t.Steps[i].StartedAt = nil
				t.Steps[i].Error = ""
			}
		}
		t.UpdatedAt = time.Now().UTC()
		if err := s.saveLocked(t); err != nil {
			return err
		}
	}
	return nil
}

func clone(t *Task) *Task {
	b, _ := json.Marshal(t)
	var c Task
	_ = json.Unmarshal(b, &c)
	return &c
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "task_" + hex.EncodeToString(b[:])
}
