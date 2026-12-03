package credential

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreEncryptsSecretsAndNeverReturnsThemAsMetadata(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root, bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := store.Upsert("tenant_a", UpsertRequest{
		Provider: "qwen", APIKey: "super-secret-api-key-1234",
		BaseURL: "https://example.com/compatible-mode/v1/", Model: "qwen-test", Label: "Production Qwen",
	})
	if err != nil {
		t.Fatal(err)
	}
	if metadata.KeyHint != "••••1234" || metadata.Version != 1 || metadata.BaseURL != "https://example.com/compatible-mode/v1" {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
	b, err := os.ReadFile(filepath.Join(root, "tenant_a", "qwen.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("super-secret")) || bytes.Contains(b, []byte("qwen-test")) {
		t.Fatal("credential plaintext leaked into encrypted envelope")
	}
	fileInfo, _ := os.Stat(filepath.Join(root, "tenant_a", "qwen.json"))
	dirInfo, _ := os.Stat(filepath.Join(root, "tenant_a"))
	if fileInfo.Mode().Perm() != 0o600 || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("unsafe credential permissions file=%o dir=%o", fileInfo.Mode().Perm(), dirInfo.Mode().Perm())
	}
	listed, err := store.List("tenant_a")
	if err != nil || len(listed) != 1 {
		t.Fatalf("list failed: %+v %v", listed, err)
	}
	serialized := strings.TrimSpace(string(mustJSON(t, listed)))
	if strings.Contains(serialized, "super-secret") {
		t.Fatal("credential metadata leaked the API key")
	}
	secret, err := store.Resolve("tenant_a", "qwen")
	if err != nil || secret.APIKey != "super-secret-api-key-1234" {
		t.Fatalf("resolve failed: %+v %v", secret, err)
	}
}

func TestStoreIsTenantScopedAndRotationPreservesBlankSecret(t *testing.T) {
	store, _ := NewStore(t.TempDir(), bytes.Repeat([]byte{9}, 32))
	_, _ = store.Upsert("tenant_a", UpsertRequest{Provider: "qwen", APIKey: "key-a-9999", BaseURL: "https://a.example/v1", Model: "model-a"})
	if _, err := store.Resolve("tenant_b", "qwen"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant resolve must be not found, got %v", err)
	}
	metadata, err := store.Upsert("tenant_a", UpsertRequest{Provider: "qwen", Model: "model-b"})
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := store.Resolve("tenant_a", "qwen")
	if metadata.Version != 2 || secret.APIKey != "key-a-9999" || secret.Model != "model-b" {
		t.Fatalf("rotation failed metadata=%+v secret=%+v", metadata, secret)
	}
}

func TestStoreRejectsUnsafeEndpointAndWrongMasterKey(t *testing.T) {
	root := t.TempDir()
	store, _ := NewStore(root, bytes.Repeat([]byte{1}, 32))
	if _, err := store.Upsert("tenant_a", UpsertRequest{Provider: "qwen", APIKey: "key", BaseURL: "http://external.example/v1", Model: "model"}); err == nil {
		t.Fatal("expected insecure external endpoint to be rejected")
	}
	_, _ = store.Upsert("tenant_a", UpsertRequest{Provider: "qwen", APIKey: "key", BaseURL: "https://example.com/v1", Model: "model"})
	other, _ := NewStore(root, bytes.Repeat([]byte{2}, 32))
	if _, err := other.Resolve("tenant_a", "qwen"); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("expected authenticated decryption failure, got %v", err)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
