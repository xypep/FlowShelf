package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
)

func TestPagesAreNeverCached(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	anon := newClient(t, srv.Handler())

	responses := map[string]*http.Response{
		"sign-in page":       anon.get("/login").Result(),
		"redirect to login":  anon.get("/settings/users").Result(),
		"home (member)":      admin.get("/").Result(),
		"user admin":         admin.get("/settings/users").Result(),
		"404 page":           admin.get("/does-not-exist").Result(),
		"failed sign-in":     anon.post("/login", url.Values{"username": {"x"}, "password": {"y"}}).Result(),
		"successful sign-in": newClient(t, srv.Handler()).post("/login", url.Values{"username": {adminName}, "password": {adminPassword}}).Result(),
	}
	for name, res := range responses {
		if got := res.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", name, got)
		}
	}
	// Versioned static assets stay cacheable.
	body := anon.get("/login").Body.String()
	start := strings.Index(body, `/static/css/base.css?v=`)
	if start < 0 {
		t.Fatal("stylesheet link not found")
	}
	asset := body[start : start+strings.Index(body[start:], `"`)]
	if got := anon.get(asset).Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("static asset Cache-Control = %q, want immutable", got)
	}
}

func TestSigningInAgainEndsThePreviousSession(t *testing.T) {
	srv := newTestServer(t)
	ada := addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	bob := addUser(t, srv, "bob", store.RoleViewer, store.UserActive)
	ctx := context.Background()

	c := newClient(t, srv.Handler())
	c.login("ada", adminPassword)
	first := c.cookies[sessionCookie].Value
	c.login("bob", adminPassword)
	second := c.cookies[sessionCookie].Value
	if first == second {
		t.Fatal("session token was reused for another account")
	}
	if n, _ := srv.queries.CountUserSessions(ctx, ada.ID); n != 0 {
		t.Errorf("ada still has %d session(s) after the browser signed in as bob", n)
	}
	if n, _ := srv.queries.CountUserSessions(ctx, bob.ID); n != 1 {
		t.Errorf("bob has %d session(s), want 1", n)
	}
	// The old token is worthless, even if someone kept a copy.
	old := newClient(t, srv.Handler())
	old.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: first}
	if rec := old.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("replaced session still works: GET / = %d", rec.Code)
	}
}
