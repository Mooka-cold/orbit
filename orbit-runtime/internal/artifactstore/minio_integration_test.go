package artifactstore

import (
	"context"
	"io"
	"os"
	"testing"
	"time"
)

func TestMinIOPutAndGet(t *testing.T) {
	endpoint := os.Getenv("ORBIT_TEST_OBJECT_ENDPOINT")
	if endpoint == "" {
		t.Skip("ORBIT_TEST_OBJECT_ENDPOINT is not configured")
	}
	ctx := context.Background()
	store, err := NewMinIO(ctx, endpoint, "orbit-test-artifacts", os.Getenv("ORBIT_TEST_OBJECT_ACCESS_KEY"), os.Getenv("ORBIT_TEST_OBJECT_SECRET_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	key := "tenant-a/run-a/report-" + time.Now().UTC().Format("150405.000000") + ".md"
	want := []byte("# Orbit artifact\n")
	if err := store.Put(ctx, key, "text/markdown", want); err != nil {
		t.Fatal(err)
	}
	reader, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil || string(got) != string(want) {
		t.Fatalf("artifact round trip: got=%q err=%v", got, err)
	}
}
