package business

import (
	"context"
	"os"
	"testing"
)

func TestPostgresBusinessProjection(t *testing.T) {
	databaseURL := os.Getenv("ORBIT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("ORBIT_TEST_DATABASE_URL is not set")
	}
	store, err := New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Reconcile(context.Background(), "tenant_demo"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
}
