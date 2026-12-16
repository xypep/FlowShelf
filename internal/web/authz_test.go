package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

// guardedHandler wires the real middleware chain around probe routes, so the
// permission middleware is tested exactly as the application uses it.
func guardedHandler(s *Server) http.Handler {
	ok := func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("granted")) }
	r := chi.NewRouter()
	r.Use(s.csrfProtect, s.loadSession)
	r.Get("/login", s.handleLoginForm)
	r.Post("/login", s.handleLoginSubmit)
	r.With(s.requireLogin).Get("/members", ok)
	r.With(s.requirePermission(authz.CreateEntry)).Get("/upload", ok)
	r.With(s.requirePermission(authz.CreateEntry)).Post("/upload", ok)
	r.With(s.requirePermission(authz.ModerateContent)).Get("/moderation", ok)
	r.With(s.requirePermission(authz.ManageUsers)).Get("/admin", ok)
	return r
}

func TestPermissionMiddleware(t *testing.T) {
	srv := newTestServer(t)
	addUser(t, srv, "vera", store.RoleViewer, store.UserActive)
	addUser(t, srv, "uma", store.RoleUploader, store.UserActive)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	addUser(t, srv, "carl", store.RoleCustom1, store.UserActive)
	h := guardedHandler(srv)

	// Expected status per user and route. 303 = sent to sign-in, 403 = denied.
	routes := []string{"/members", "/upload", "/moderation", "/admin"}
	cases := []struct {
		user string
		want [4]int
	}{
		{"", [4]int{303, 303, 303, 303}},
		{"vera", [4]int{200, 403, 403, 403}},
		{"carl", [4]int{200, 403, 403, 403}},
		{"uma", [4]int{200, 200, 403, 403}},
		{"mona", [4]int{200, 200, 200, 403}},
		{adminName, [4]int{200, 200, 200, 200}},
	}
	for _, tc := range cases {
		c := newClient(t, h)
		if tc.user != "" {
			c.login(tc.user, adminPassword)
		}
		for i, route := range routes {
			if rec := c.get(route); rec.Code != tc.want[i] {
				t.Errorf("user %q GET %s = %d, want %d", tc.user, route, rec.Code, tc.want[i])
			}
		}
	}
}

func TestCustomRoleFollowsItsConfiguredLevel(t *testing.T) {
	srv := newTestServer(t)
	addUser(t, srv, "carl", store.RoleCustom1, store.UserActive)
	h := guardedHandler(srv)
	c := newClient(t, h)
	c.login("carl", adminPassword)

	if rec := c.get("/upload"); rec.Code != http.StatusForbidden {
		t.Fatalf("custom role at viewer tier: /upload = %d, want 403", rec.Code)
	}
	if err := srv.users.UpdateCustomRole(t.Context(), store.RoleCustom1, "Family", store.LevelUploader); err != nil {
		t.Fatal(err)
	}
	// Takes effect immediately, without signing in again.
	if rec := c.get("/upload"); rec.Code != http.StatusOK {
		t.Fatalf("custom role at uploader tier: /upload = %d, want 200", rec.Code)
	}
}

func TestRoleChangeAppliesToRunningSession(t *testing.T) {
	srv := newTestServer(t)
	user := addUser(t, srv, "uma", store.RoleUploader, store.UserActive)
	c := newClient(t, guardedHandler(srv))
	c.login("uma", adminPassword)
	if rec := c.get("/upload"); rec.Code != http.StatusOK {
		t.Fatalf("/upload = %d", rec.Code)
	}
	if err := srv.users.SetRole(t.Context(), user.ID, store.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if rec := c.get("/upload"); rec.Code != http.StatusForbidden {
		t.Errorf("demoted user still reaches /upload: %d", rec.Code)
	}
}

func TestAnonymousIsSentToLoginWithReturnPath(t *testing.T) {
	srv := newTestServer(t)
	h := guardedHandler(srv)

	rec := get(t, h, "/admin?tab=users")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	want := "/login?next=" + url.QueryEscape("/admin?tab=users")
	if got := rec.Header().Get("Location"); got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	// HTMX: full-page redirect header instead of swapping a login form into a fragment.
	rec = get(t, h, "/admin", "HX-Request", "true")
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") == "" {
		t.Errorf("HTMX request: status %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}

	// A non-GET request from an anonymous visitor is refused, not redirected.
	c := newClient(t, h)
	req := httptest.NewRequest(http.MethodPost, "/upload", nil)
	req.Header.Set(csrfHeader, c.csrf())
	if rec := c.do(req); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous POST = %d, want 401", rec.Code)
	}
}
