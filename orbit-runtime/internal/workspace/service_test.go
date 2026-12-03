package workspace

import (
	"context"
	"strings"
	"testing"

	"orbit-runtime/internal/artifactstore"
)

func TestResourceRoundTripAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	service, err := New(ctx, "", &artifactstore.Local{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	csv := []byte("date,store,sales\n2026-08-20,A,10\n")
	value, err := service.PutResource(ctx, "tenant_a", "workspace_default", "sales.csv", "text/csv", "file.upload", "user_a", csv)
	if err != nil {
		t.Fatal(err)
	}
	if value.Kind != "dataset" || !strings.Contains(string(value.Schema), "sales") {
		t.Fatalf("schema not inferred: %+v", value)
	}
	read, media, err := service.ReadResource(ctx, "tenant_a", value.ID)
	if err != nil || media != "text/csv" || string(read) != string(csv) {
		t.Fatalf("round trip failed: %s %s %v", read, media, err)
	}
	if _, err := service.Resource(ctx, "tenant_b", value.ID); err == nil {
		t.Fatal("cross-tenant resource leaked")
	}
	if _, err := service.CreateLink(ctx, "tenant_a", "workspace_default", "unsafe", "http://127.0.0.1/private", "user_a"); err == nil {
		t.Fatal("insecure link accepted")
	}
}
