package teammemory

import (
	"strings"
	"testing"
	"time"
)

func TestSelectAssetsEnforcesScopeStateAndBudget(t *testing.T) {
	now := time.Now().UTC()
	expired := now.Add(-time.Hour)
	assets := []Asset{
		{ID: "good", State: StatePublished, Confidence: ConfidenceStrong, Repository: "orbit", Branch: "main", Title: "需求路由规则", Content: strings.Repeat("验", 5000), UpdatedAt: now},
		{ID: "wrong-repo", State: StatePublished, Repository: "other", Title: "需求路由规则", Content: "wrong"},
		{ID: "candidate", State: StateCandidate, Repository: "orbit", Title: "需求路由规则", Content: "draft"},
		{ID: "expired", State: StatePublished, Repository: "orbit", Title: "需求路由规则", Content: "old", ValidTo: &expired},
		{ID: "unrelated", State: StatePublished, Title: "销售日报", Content: "not relevant"},
	}
	got := selectAssets(assets, "实现需求路由规则", "orbit", "main", now)
	if len(got) != 1 || got[0].ID != "good" {
		t.Fatalf("unexpected selection: %+v", got)
	}
	if len([]rune(got[0].Content)) > 4000 || !strings.Contains(got[0].SelectionReason, "审核") {
		t.Fatalf("pack bounds or reason missing: %+v", got[0])
	}
}

func TestFingerprintIsStableAndContentSensitive(t *testing.T) {
	req := CreateCandidateRequest{TeamID: "team", Type: AssetWiki, Title: "title", Content: "content", SourceRunID: "run_1"}
	if fingerprint(req) != fingerprint(req) {
		t.Fatal("fingerprint is not stable")
	}
	req.Content = "changed"
	if fingerprint(req) == fingerprint(CreateCandidateRequest{TeamID: "team", Type: AssetWiki, Title: "title", Content: "content", SourceRunID: "run_1"}) {
		t.Fatal("content must affect fingerprint")
	}
}
