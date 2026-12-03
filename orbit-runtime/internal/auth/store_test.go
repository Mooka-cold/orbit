package auth

import "testing"

func TestSessionSurvivesStoreRestart(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Setup("tenant_a", "admin@example.com", "Admin", "a-secure-password"); err != nil {
		t.Fatal(err)
	}
	token, _, err := store.Login("admin@example.com", "a-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	session, err := restarted.Authenticate(token)
	if err != nil || session.User.TenantID != "tenant_a" {
		t.Fatalf("persisted session was lost: session=%+v err=%v", session, err)
	}
}

func TestPasswordSessionsAndTenantUserScope(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if needs, _ := store.NeedsSetup(); !needs {
		t.Fatal("fresh store should require setup")
	}
	admin, err := store.Setup("tenant_a", "Admin@Example.com", "Admin", "a-secure-password")
	if err != nil || admin.TenantID != "tenant_a" || admin.Role != RolePlatformAdmin {
		t.Fatalf("setup: %+v %v", admin, err)
	}
	if _, _, err := store.Login("admin@example.com", "wrong-password"); err != ErrInvalidCredentials {
		t.Fatalf("expected invalid credentials, got %v", err)
	}
	token, session, err := store.Login("admin@example.com", "a-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	if session.User.TenantID != "tenant_a" {
		t.Fatalf("wrong tenant: %+v", session)
	}
	if _, err := store.Authenticate(token); err != nil {
		t.Fatal(err)
	}
	store.Logout(token)
	if _, err := store.Authenticate(token); err != ErrInvalidSession {
		t.Fatalf("logout should revoke session: %v", err)
	}
	if _, err := store.CreateUser("tenant_b", "member@example.com", "Member", "another-secure-password", RoleMember); err != nil {
		t.Fatal(err)
	}
	users, err := store.ListUsers("tenant_a", false)
	if err != nil || len(users) != 1 {
		t.Fatalf("tenant user leak: %+v %v", users, err)
	}
}
