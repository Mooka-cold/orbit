package business

import (
	"testing"
	"time"
)

func TestTaskStateUsesBusinessLanguageAndRisk(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		run, wantStatus, wantHealth string
		created, updated            time.Time
	}{
		{"queued", "queued", "normal", now, now},
		{"awaiting_approval", "waiting_me", "attention", now, now},
		{"failed", "failed", "high_risk", now, now},
		{"running", "at_risk", "high_risk", now.Add(-2 * time.Hour), now},
		{"running", "at_risk", "attention", now, now.Add(-20 * time.Minute)},
	}
	for _, tt := range tests {
		status, health, _ := taskState(tt.run, tt.created, tt.updated, nil, 30)
		if status != tt.wantStatus || health != tt.wantHealth {
			t.Fatalf("%s: got %s/%s want %s/%s", tt.run, status, health, tt.wantStatus, tt.wantHealth)
		}
	}
}

func TestStableTaskID(t *testing.T) {
	a := stableTaskID("run_1")
	if a != stableTaskID("run_1") || a == stableTaskID("run_2") {
		t.Fatalf("stable task id is not deterministic: %s", a)
	}
}
