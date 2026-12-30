package tenancy

import (
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/pgtest"
	"testing"
)

func TestAccountLifecycle(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { exerciseRegistry(t, "file:"+t.TempDir()+"/registry.db") })
	t.Run("Postgres", func(t *testing.T) { _, uri := pgtest.Open(t); exerciseRegistry(t, uri) })
}

func exerciseRegistry(t *testing.T, uri string) {
	r, err := Open(uri, "operator", true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := Open(uri, "other", false); err == nil {
		t.Fatal("accepted changed owner")
	}
	if _, err = r.Manage("disable", "operator"); err == nil {
		t.Fatal("disabled owner")
	}
	const password = "test-password-value"
	var subjects []string
	for _, login := range []string{"alice", "bob"} {
		code, err := r.Manage("invite", login)
		if err != nil {
			t.Fatal(err)
		}
		if r.Enroll(login, code, "short") == nil || r.Enroll(login, code, password) != nil || r.Enroll(login, code, password) == nil {
			t.Fatal("enrollment policy")
		}
		sub, ok := r.Login(login, password, nil)
		if !ok {
			t.Fatal("login")
		}
		subjects = append(subjects, sub)
	}
	results := make(chan error, 2)
	for _, sub := range subjects {
		go func() { results <- r.Bind(sub, "main", "shared@example.invalid") }()
	}
	if (<-results == nil) == (<-results == nil) {
		t.Fatal("expected one binding winner")
	}
	if err = r.Bind("operator", "main", "shared@example.invalid"); err == nil {
		t.Fatal("owner acquired guest binding")
	}
	sub := subjects[0]
	a, _ := r.Active(sub)
	cookie, err := r.Session(sub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Resolve(cookie); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Manage("revoke", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Resolve(cookie); err == nil {
		t.Fatal("stale cookie")
	}
	if _, err = r.Active(sub); err == nil {
		t.Fatal("stale grant")
	}
	code, err := r.Manage("reset", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Login("alice", password, nil); ok {
		t.Fatal("stale password")
	}
	if r.Enroll("alice", code, password+"2") != nil {
		t.Fatal("reenroll")
	}
	fresh, ok := r.Login("alice", password+"2", nil)
	b, err := r.Active(fresh)
	if !ok || err != nil || a.ID != b.ID || fresh == sub {
		t.Fatal("workspace identity changed or generation reused")
	}
	cookie, err = r.Session(fresh)
	if err != nil || r.SignOut(cookie) != nil {
		t.Fatal("logout")
	}
	if _, err = r.Resolve(cookie); err == nil {
		t.Fatal("stale cookie after logout")
	}
	if _, err = r.Manage("disable", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Manage("invite", "alice"); err == nil {
		t.Fatal("reused login")
	}
	if _, err = r.Active(subjects[1]); err != nil {
		t.Fatal(err)
	}
}
