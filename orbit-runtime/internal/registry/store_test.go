package registry

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTenantRegistryAndArgumentBoundCapability(t *testing.T) {
	store, err := NewStore(t.TempDir(), []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Upsert("tenant_a", Manifest{Name: "private.erp", Description: "tenant ERP"}); err != nil {
		t.Fatal(err)
	}
	items, _ := store.List("tenant_b", "private.erp")
	if len(items) != 0 {
		t.Fatalf("tenant skill leaked: %+v", items)
	}
	args := json.RawMessage(`{"report":"daily"}`)
	token, err := store.IssueCapability(CapabilityClaims{TenantID: "tenant_a", RunID: "run_1", Skill: "csv.read", ExpiresAt: time.Now().Add(time.Minute)}, args)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := store.VerifyCapability(token, args)
	if err != nil || claims.TenantID != "tenant_a" {
		t.Fatalf("verify capability: %+v %v", claims, err)
	}
	if _, err := store.VerifyCapability(token, json.RawMessage(`{"report":"monthly"}`)); err == nil {
		t.Fatal("capability must be bound to an exact argument hash")
	}
}
