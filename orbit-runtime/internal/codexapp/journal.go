package codexapp

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Native sessions are only reusable for the same enterprise step and security
// identity. The journal lives outside the model's writable Git worktree.
type threadJournal struct {
	ThreadID string `json:"thread_id"`
	Scope    string `json:"scope"`
	StepID   string `json:"step_id"`
	Role     string `json:"role"`
	AgentID  string `json:"agent_id"`
	ReadOnly bool   `json:"read_only"`
}

func (r *AppServer) journalPath(input ExecuteRequest) (string, string) {
	identity, _ := json.Marshal(struct {
		Tenant    string
		Run       string
		Workspace string
		Step      string
		Role      string
		Agent     string
		ReadOnly  bool
	}{input.TenantID, input.RunID, input.WorkspaceID, input.StepID, input.Role, input.AgentID, input.ReadOnly})
	scope := fmt.Sprintf("%x", sha256.Sum256(identity))
	return filepath.Join(r.config.DataRoot, "codex-locks", input.TenantID, input.RunID+".threads", scope+".json"), scope
}

func (r *AppServer) recoverThread(input ExecuteRequest) (string, error) {
	path, scope := r.journalPath(input)
	explicit := strings.TrimSpace(input.ThreadID)
	if explicit != "" {
		// An explicit caller-provided ID takes precedence, but may never borrow a
		// previously journaled thread from another role/agent/sandbox boundary.
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			journal, err := readThreadJournal(filepath.Join(filepath.Dir(path), entry.Name()))
			if err != nil {
				return "", err
			}
			if journal.ThreadID == explicit && journal.Scope != scope {
				return "", errors.New("Codex native thread belongs to a different step, role, agent, or sandbox scope")
			}
		}
		return explicit, nil
	}
	journal, err := readThreadJournal(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if journal.Scope != scope {
		return "", errors.New("Codex native thread journal scope mismatch")
	}
	return journal.ThreadID, nil
}

func readThreadJournal(path string) (threadJournal, error) {
	var journal threadJournal
	data, err := os.ReadFile(path)
	if err != nil {
		return journal, err
	}
	if err := json.Unmarshal(data, &journal); err != nil {
		return journal, fmt.Errorf("invalid Codex native thread journal: %w", err)
	}
	if journal.ThreadID == "" || journal.Scope == "" {
		return journal, errors.New("incomplete Codex native thread journal")
	}
	return journal, nil
}

func (r *AppServer) saveThread(input ExecuteRequest, threadID string) error {
	path, scope := r.journalPath(input)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(threadJournal{ThreadID: threadID, Scope: scope, StepID: input.StepID, Role: input.Role, AgentID: input.AgentID, ReadOnly: input.ReadOnly})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".thread-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
