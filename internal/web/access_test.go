package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// Addresses a visitor needs to sign in or to get an account. They must work
// without an account in both access modes.
var alwaysOpen = []string{"/login", "/healthz", "/static/css/base.css", "/static/js/htmx.min.js"}

func TestPrivateModeIsMembersOnly(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval)) // access_mode defaults to private
	anon := newClient(t, srv.Handler())

	// Every content address leads to the sign-in page, whether it exists or not.
	for _, path := range []string{"/", "/settings/users", "/e/42", "/c/games", "/search?q=x", "/does-not-exist", "/files/abc/download"} {
		rec := anon.get(path)
		if rec.Code != http.StatusSeeOther {
			t.Errorf("GET %s = %d, want 303", path, rec.Code)
			continue
		}
		want := "/login"
		if path != "/" {
			want += "?next=" + url.QueryEscape(path)
		}
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("GET %s → %q, want %q", path, got, want)
		}
		if rec.Body.Len() > 0 && strings.Contains(rec.Body.String(), "FlowShelf") {
			t.Errorf("GET %s leaked page content to an anonymous visitor", path)
		}
	}
	// Writing requests are refused, not redirected.
	for _, path := range []string{"/", "/settings/users", "/does-not-exist"} {
		if rec := anon.post(path, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("POST %s = %d, want 401", path, rec.Code)
		}
	}
	// HTMX fragments ask the browser for a full-page redirect.
	rec := get(t, srv.Handler(), "/c/games", "HX-Request", "true")
	if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("HX-Redirect"), "/login") {
		t.Errorf("HTMX request = %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}

	// The way in stays open.
	for _, path := range append([]string{"/register"}, alwaysOpen...) {
		if rec := anon.get(path); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200 in private mode", path, rec.Code)
		}
	}

	// A member gets in – and is taken to the page they asked for.
	addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	rec = anon.post("/login", url.Values{"username": {"ada"}, "password": {adminPassword}, "next": {"/does-not-exist"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/does-not-exist" {
		t.Fatalf("login = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := anon.get("/"); rec.Code != http.StatusOK {
		t.Errorf("member GET / = %d, want 200", rec.Code)
	}
	if rec := anon.get("/does-not-exist"); rec.Code != http.StatusNotFound {
		t.Errorf("member GET /does-not-exist = %d, want 404", rec.Code)
	}
	if rec := anon.get("/settings/users"); rec.Code != http.StatusForbidden {
		t.Errorf("viewer GET /settings/users = %d, want 403", rec.Code)
	}

	// Signing out closes the door again.
	anon.post("/logout", nil)
	if rec := anon.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("after sign-out GET / = %d, want 303", rec.Code)
	}
}

func TestPrivateModeInviteLinksStayReachable(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationInvite))
	link := createInvite(t, adminClient(t, srv), store.RoleViewer)
	visitor := newClient(t, srv.Handler())
	if rec := visitor.get(link); rec.Code != http.StatusOK {
		t.Fatalf("invite page in private mode = %d, want 200", rec.Code)
	}
	form := signupValues("invited")
	form.Set("invite", strings.TrimPrefix(link, "/invite/"))
	if rec := visitor.post("/register", form); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("register = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := visitor.get("/"); rec.Code != http.StatusOK {
		t.Errorf("new member GET / = %d, want 200", rec.Code)
	}
}

func TestPrivateModeDoesNotTrustBadSessions(t *testing.T) {
	srv := newTestServer(t)
	forged := newClient(t, srv.Handler())
	forged.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: "forged-token-value"}
	if rec := forged.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("forged session cookie: GET / = %d, want 303", rec.Code)
	}

	// A member whose account gets disabled is locked out on the next request.
	user := addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	ada := newClient(t, srv.Handler())
	ada.login("ada", adminPassword)
	if rec := ada.get("/"); rec.Code != http.StatusOK {
		t.Fatalf("member GET / = %d", rec.Code)
	}
	if err := srv.users.SetStatus(t.Context(), user.ID, store.UserDisabled); err != nil {
		t.Fatal(err)
	}
	if rec := ada.get("/"); rec.Code != http.StatusSeeOther {
		t.Errorf("disabled member GET / = %d, want 303", rec.Code)
	}
}

func TestPublicModeLetsVisitorsBrowse(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	anon := newClient(t, srv.Handler())

	rec := anon.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200 in public mode", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `href="/login"`) || strings.Contains(body, `action="/logout"`) {
		t.Error("anonymous visitor should see the sign-in link, not the member navigation")
	}
	for _, path := range alwaysOpen {
		if rec := anon.get(path); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}
	// Unknown pages are honest 404s, there is nothing to hide.
	if rec := anon.get("/does-not-exist"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /does-not-exist = %d, want 404", rec.Code)
	}
	// Public does not mean open: member and admin areas keep their own checks.
	if rec := anon.get("/settings/users"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("GET /settings/users = %d → %q, want redirect to sign-in", rec.Code, rec.Header().Get("Location"))
	}
	if rec := anon.post("/settings/users", url.Values{"username": {"mallory"}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST /settings/users = %d, want 401", rec.Code)
	}
}

func TestSearchEnginesAreKeptOutOfPrivateInstances(t *testing.T) {
	private := get(t, newTestServer(t).Handler(), "/login")
	if got := private.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("private: X-Robots-Tag = %q", got)
	}
	public := get(t, newTestServer(t, publicAccess).Handler(), "/")
	if got := public.Header().Get("X-Robots-Tag"); got != "" {
		t.Errorf("public: X-Robots-Tag = %q, want none", got)
	}
}

func TestSetupComesBeforeTheAccessGate(t *testing.T) {
	for _, mode := range []config.AccessMode{config.AccessPrivate, config.AccessPublic} {
		srv := newFreshServer(t, func(c *config.Config) { c.AccessMode = mode })
		rec := get(t, srv.Handler(), "/")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
			t.Errorf("%s: fresh instance GET / = %d → %q, want /setup", mode, rec.Code, rec.Header().Get("Location"))
		}
		if rec := get(t, srv.Handler(), "/setup"); rec.Code != http.StatusOK {
			t.Errorf("%s: GET /setup = %d", mode, rec.Code)
		}
	}
}
