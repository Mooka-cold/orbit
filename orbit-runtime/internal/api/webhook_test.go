package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"orbit-runtime/internal/work"
)

func TestSignedWebhookAndIdempotency(t *testing.T) {
	store, err := work.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	draft, _ := store.CreateDraft("tenant_a", work.CreateDraftRequest{Prompt: "经营日报"})
	if _, err := store.Publish("tenant_a", draft.ID); err != nil {
		t.Fatal(err)
	}
	trigger, secret, err := store.CreateTrigger("tenant_a", draft.ID, work.CreateTriggerRequest{Type: "webhook"})
	if err != nil {
		t.Fatal(err)
	}
	server := (&Server{works: store, workManager: work.NewManager(store)}).Handler()
	body := []byte(`{"csv":"date,store,sales\n2026-08-17,A,100\n2026-08-18,A,50"}`)
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	key := sha256.Sum256([]byte(secret))
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	signature := hex.EncodeToString(mac.Sum(nil))

	invoke := func(sig string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/triggers/webhook/"+trigger.ID, bytes.NewReader(body))
		req.Header.Set("X-Orbit-Timestamp", timestamp)
		req.Header.Set("X-Orbit-Signature", sig)
		req.Header.Set("Idempotency-Key", "business-event-1")
		response := httptest.NewRecorder()
		server.ServeHTTP(response, req)
		return response
	}
	if response := invoke("bad-signature"); response.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature status=%d body=%s", response.Code, response.Body.String())
	}
	first := invoke(signature)
	if first.Code != http.StatusAccepted {
		t.Fatalf("valid webhook status=%d body=%s", first.Code, first.Body.String())
	}
	var firstRun work.Run
	if err := json.Unmarshal(first.Body.Bytes(), &firstRun); err != nil {
		t.Fatal(err)
	}
	second := invoke(signature)
	var secondRun work.Run
	_ = json.Unmarshal(second.Body.Bytes(), &secondRun)
	if second.Code != http.StatusAccepted || firstRun.ID != secondRun.ID {
		t.Fatalf("webhook was not idempotent: first=%s second=%s", firstRun.ID, secondRun.ID)
	}
}
