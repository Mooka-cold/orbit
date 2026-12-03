package auth

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPostgresSessionSurvivesRestartAndTenantScope(t *testing.T) {
	databaseURL := os.Getenv("ORBIT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("ORBIT_TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := NewPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	needs, err := store.NeedsSetup()
	if err != nil {
		t.Fatal(err)
	}
	suffix := time.Now().UTC().Format("150405000000000")
	tenantA, tenantB := "auth_a_"+suffix, "auth_b_"+suffix
	emailA, emailB := "admin-"+suffix+"@orbit.test", "member-"+suffix+"@orbit.test"
	if needs {
		if _, err := store.Setup(tenantA, emailA, "Orbit Test", "orbit-test-password"); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := store.CreateUser(tenantA, emailA, "Orbit Test", "orbit-test-password", RoleTenantAdmin); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateUser(tenantB, emailB, "Member", "orbit-member-password", RoleMember); err != nil {
		t.Fatal(err)
	}
	token, session, err := store.Login(emailA, "orbit-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if session.User.TenantID != tenantA {
		t.Fatalf("wrong login tenant: %+v", session)
	}
	store.Close()
	restarted, err := NewPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	persisted, err := restarted.Authenticate(token)
	if err != nil || persisted.User.TenantID != tenantA {
		t.Fatalf("session lost across restart: %+v %v", persisted, err)
	}
	users, err := restarted.ListUsers(tenantA, false)
	if err != nil || len(users) != 1 || users[0].TenantID != tenantA {
		t.Fatalf("tenant user scope failed: %+v %v", users, err)
	}
}
