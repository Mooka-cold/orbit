package enterprise

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestSessionLookupIsTenantScoped(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateTenant(CreateTenantRequest{Name: "Other Co"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.CreateSession("tenant_demo", CreateSessionRequest{Title: "private"}, "model")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Session(other.ID, session.ID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("cross-tenant session lookup must be not found, got %v", err)
	}
	otherSessions, err := store.ListSessions(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherSessions) != 0 {
		t.Fatalf("cross-tenant list leaked %d sessions", len(otherSessions))
	}
}

func TestAppendEventPreservesRuntimeAndOrbitOrder(t *testing.T) {
	store, _ := NewStore(t.TempDir())
	session, _ := store.CreateSession("tenant_demo", CreateSessionRequest{}, "model")
	for _, runtimeSeq := range []int64{8, 9} {
		err := store.AppendEvent("tenant_demo", session.ID, SessionEvent{
			RuntimeSeq: runtimeSeq, Type: "assistant/message", Data: json.RawMessage(`{"ok":true}`),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	got, _ := store.Session("tenant_demo", session.ID)
	if got.Events[0].Seq != 1 || got.Events[1].Seq != 2 || got.Events[1].RuntimeSeq != 9 {
		t.Fatalf("unexpected event order: %+v", got.Events)
	}
}

type fakeRuntime struct{}

func (fakeRuntime) Status(tenantID, workspaceID string) RuntimeStatus {
	return RuntimeStatus{State: RuntimeReady, TenantID: tenantID, WorkspaceID: workspaceID}
}
func (fakeRuntime) Prompt(_ context.Context, tenantID, workspaceID, sessionID, content string, sink func(SessionEvent) error) (string, int, error) {
	if err := sink(SessionEvent{RuntimeSeq: 6, Type: "assistant/chunk", Data: json.RawMessage(`{"chunk":{"type":"text-delta","text":"do"}}`)}); err != nil {
		return "", 0, err
	}
	data := json.RawMessage(`{"message":{"content":[{"type":"text","text":"done"}]}}`)
	if err := sink(SessionEvent{RuntimeSeq: 7, Type: "assistant/message", Data: data}); err != nil {
		return "", 0, err
	}
	return tenantID + "/" + workspaceID + "/" + sessionID + ":" + content, 3, nil
}
func (fakeRuntime) Close(context.Context) error                { return nil }
func (fakeRuntime) ReloadTenant(context.Context, string) error { return nil }

func TestControllerPersistsRuntimeEventsAndGeneration(t *testing.T) {
	store, _ := NewStore(t.TempDir())
	controller := NewController(store, fakeRuntime{}, "model")
	session, _ := controller.CreateSession("tenant_demo", CreateSessionRequest{WorkspaceID: "workspace_a"})
	result, err := controller.Prompt(context.Background(), "tenant_demo", session.ID, PromptRequest{Content: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if result.State != string(SessionIdle) {
		t.Fatalf("unexpected result: %+v", result)
	}
	got, _ := controller.Session("tenant_demo", session.ID)
	if got.RuntimeGeneration != 3 || got.State != SessionIdle || len(got.Events) != 1 {
		t.Fatalf("session was not durably updated: %+v", got)
	}
}
