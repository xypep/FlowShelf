package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/users"
)

func loginValues(username, password string) url.Values {
	return url.Values{"username": {username}, "password": {password}}
}

// addUser creates an extra account for a test.
func addUser(t *testing.T, srv *Server, name, role string, status store.UserStatus) users.User {
	t.Helper()
	user, err := srv.users.Create(context.Background(), users.CreateParams{
		Username: name, Password: adminPassword, Role: role, Status: status,
	})
	if err != nil {
		t.Fatalf("create user %s: %v", name, err)
	}
	return user
}

func TestLoginAndLogout(t *testing.T) {
	srv := newTestServer(t)
	c := newClient(t, srv.Handler())

	rec := c.get("/login")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="csrf_token"`) {
		t.Fatalf("login page = %d, csrf field present: %v", rec.Code, strings.Contains(rec.Body.String(), `name="csrf_token"`))
	}

	rec = c.post("/login", loginValues(adminName, adminPassword))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("login = %d → %q, want 303 → /", rec.Code, rec.Header().Get("Location"))
	}
	var session *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookie {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("no session cookie set")
	}
	if !session.HttpOnly || session.SameSite != http.SameSiteLaxMode || session.Path != "/" {
		t.Errorf("session cookie flags: HttpOnly=%v SameSite=%v Path=%q", session.HttpOnly, session.SameSite, session.Path)
	}
	if session.Secure {
		t.Error("Secure flag must not be set for a plain-http base_url")
	}
	if session.MaxAge <= 0 {
		t.Errorf("session cookie MaxAge = %d", session.MaxAge)
	}

	// Signed in: the page shows the account and a sign-out form.
	body := c.get("/").Body.String()
	if !strings.Contains(body, adminName) || !strings.Contains(body, `action="/logout"`) {
		t.Error("home page does not show the signed-in user")
	}
	// The login page sends signed-in users on.
	if rec := c.get("/login"); rec.Code != http.StatusSeeOther {
		t.Errorf("GET /login while signed in = %d, want 303", rec.Code)
	}

	rec = c.post("/logout", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, still := c.cookies[sessionCookie]; still {
		t.Error("session cookie was not cleared on logout")
	}
	if n, _ := srv.queries.CountUserSessions(context.Background(), 1); n != 0 {
		t.Errorf("session row still present after logout (%d)", n)
	}
	if body := c.get("/").Body.String(); strings.Contains(body, `action="/logout"`) {
		t.Error("still shown as signed in after logout")
	}
}

func TestLoginFailures(t *testing.T) {
	srv := newTestServer(t)
	addUser(t, srv, "waiting", store.RoleViewer, store.UserPending)
	addUser(t, srv, "blocked", store.RoleViewer, store.UserDisabled)

	cases := []struct {
		name, username, password, message string
	}{
		{"wrong password", adminName, "not-the-password", "Wrong username or password."},
		{"unknown user", "nobody", adminPassword, "Wrong username or password."},
		{"empty", "", "", "Wrong username or password."},
		{"pending", "waiting", adminPassword, "waiting for approval"},
		{"disabled", "blocked", adminPassword, "has been disabled"},
		{"pending with wrong password", "waiting", "not-the-password", "Wrong username or password."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newClient(t, srv.Handler())
			rec := c.post("/login", loginValues(tc.username, tc.password))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), tc.message) {
				t.Errorf("message %q missing", tc.message)
			}
			if _, ok := c.cookies[sessionCookie]; ok {
				t.Error("a session cookie was set for a failed login")
			}
			if strings.Contains(rec.Body.String(), tc.password) && tc.password != "" {
				t.Error("password echoed in the response")
			}
		})
	}
	if n, _ := srv.queries.CountUserSessions(context.Background(), 1); n != 0 {
		t.Errorf("failed logins created %d session(s)", n)
	}
}

func TestExpiredSession(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.SessionTTL = time.Hour })
	now := time.Now()
	srv.sessions.Now = func() time.Time { return now }
	c := newClient(t, srv.Handler())
	c.login(adminName, adminPassword)

	now = now.Add(59 * time.Minute)
	if body := c.get("/").Body.String(); !strings.Contains(body, `action="/logout"`) {
		t.Fatal("session should still be valid after 59 minutes")
	}
	now = now.Add(61 * time.Minute) // more than the TTL since the last activity
	rec := c.get("/")
	if strings.Contains(rec.Body.String(), `action="/logout"`) {
		t.Fatal("expired session is still accepted")
	}
	if _, still := c.cookies[sessionCookie]; still {
		t.Error("expired session cookie was not cleared")
	}
}

func TestSessionOfDisabledUserStopsWorking(t *testing.T) {
	srv := newTestServer(t)
	user := addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	c := newClient(t, srv.Handler())
	c.login("ada", adminPassword)

	if err := srv.users.SetStatus(context.Background(), user.ID, store.UserDisabled); err != nil {
		t.Fatal(err)
	}
	if body := c.get("/").Body.String(); strings.Contains(body, `action="/logout"`) {
		t.Error("disabled user is still signed in")
	}
}

func TestForgedSessionCookieIsIgnored(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	c := newClient(t, srv.Handler())
	c.cookies[sessionCookie] = &http.Cookie{Name: sessionCookie, Value: "forged-token-value"}
	rec := c.get("/")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `action="/logout"`) {
		t.Errorf("forged cookie: status %d, signed in: %v", rec.Code, strings.Contains(rec.Body.String(), `action="/logout"`))
	}
}

func TestCSRFProtection(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	valid := loginValues(adminName, adminPassword)

	t.Run("missing token", func(t *testing.T) {
		c := newClient(t, h)
		c.get("/login") // receives the CSRF cookie
		rec := c.postRaw("/login", valid)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if _, ok := c.cookies[sessionCookie]; ok {
			t.Error("login went through without a CSRF token")
		}
	})
	t.Run("wrong token", func(t *testing.T) {
		c := newClient(t, h)
		c.get("/login")
		form := loginValues(adminName, adminPassword)
		form.Set(csrfField, strings.Repeat("0", 64))
		if rec := c.postRaw("/login", form); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})
	t.Run("token of another visitor", func(t *testing.T) {
		attacker := newClient(t, h)
		victim := newClient(t, h)
		victim.get("/login")
		form := loginValues(adminName, adminPassword)
		form.Set(csrfField, attacker.csrf())
		if rec := victim.postRaw("/login", form); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})
	t.Run("no cookie at all", func(t *testing.T) {
		// A first-ever request that is already a POST cannot carry a valid token.
		donor := newClient(t, h)
		form := loginValues(adminName, adminPassword)
		form.Set(csrfField, donor.csrf())
		if rec := postForm(t, h, "/login", form); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})
	t.Run("cross-site origin", func(t *testing.T) {
		c := newClient(t, h)
		rec := c.post("/login", valid, "Origin", "https://evil.example")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		rec = c.post("/login", valid, "Sec-Fetch-Site", "cross-site")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Sec-Fetch-Site cross-site: status = %d, want 403", rec.Code)
		}
	})
	t.Run("same origin header is fine", func(t *testing.T) {
		c := newClient(t, h)
		rec := c.post("/login", valid, "Origin", "http://example.com") // httptest's default host
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
	})
	t.Run("header token as sent by HTMX", func(t *testing.T) {
		c := newClient(t, h)
		rec := c.postRaw("/login", valid, csrfHeader, c.csrf(), "HX-Request", "true")
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303", rec.Code)
		}
	})
	t.Run("logout needs a token", func(t *testing.T) {
		c := newClient(t, h)
		c.login(adminName, adminPassword)
		if rec := c.postRaw("/logout", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if body := c.get("/").Body.String(); !strings.Contains(body, `action="/logout"`) {
			t.Error("user was signed out by a forged request")
		}
	})
	t.Run("every unsafe method is checked", func(t *testing.T) {
		c := newClient(t, h)
		c.get("/login")
		for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
			req := httptest.NewRequest(method, "/", nil)
			if rec := c.do(req); rec.Code != http.StatusForbidden {
				t.Errorf("%s without token = %d, want 403", method, rec.Code)
			}
		}
	})
}

func TestSetupFormIsCSRFProtected(t *testing.T) {
	srv := newFreshServer(t)
	c := newClient(t, srv.Handler())
	c.get("/setup")
	if rec := c.postRaw("/setup", setupFormValues()); rec.Code != http.StatusForbidden {
		t.Fatalf("setup without token = %d, want 403", rec.Code)
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 0 {
		t.Error("setup without CSRF token created an account")
	}
}

func TestSetupSignsTheAdminIn(t *testing.T) {
	srv := newFreshServer(t)
	c := newClient(t, srv.Handler())
	if rec := c.post("/setup", setupFormValues()); rec.Code != http.StatusSeeOther {
		t.Fatalf("setup = %d", rec.Code)
	}
	if body := c.get("/").Body.String(); !strings.Contains(body, "founder") || !strings.Contains(body, `action="/logout"`) {
		t.Error("admin is not signed in after setup")
	}
}

func TestCookiesAreSecureOverHTTPS(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.BaseURL = "https://shelf.example.org" })
	c := newClient(t, srv.Handler())
	rec := c.post("/login", loginValues(adminName, adminPassword))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login = %d", rec.Code)
	}
	for _, name := range []string{sessionCookie, csrfCookie} {
		cookie := c.cookies[name]
		if cookie == nil {
			t.Fatalf("cookie %s missing", name)
		}
		if !cookie.Secure || !cookie.HttpOnly {
			t.Errorf("%s: Secure=%v HttpOnly=%v, want both true", name, cookie.Secure, cookie.HttpOnly)
		}
	}
}

func TestLoginRedirectTarget(t *testing.T) {
	srv := newTestServer(t)
	cases := map[string]string{
		"/library":               "/library",
		"/c/games?sort=new":      "/c/games?sort=new",
		"":                       "/",
		"https://evil.example":   "/",
		"//evil.example/path":    "/",
		"/\\evil.example":        "/",
		"javascript:alert(1)":    "/",
		"relative/path":          "/",
		"/ok\r\nSet-Cookie: x=1": "/",
	}
	for next, want := range cases {
		c := newClient(t, srv.Handler())
		form := loginValues(adminName, adminPassword)
		form.Set("next", next)
		rec := c.post("/login", form)
		if got := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || got != want {
			t.Errorf("next=%q → %d %q, want 303 %q", next, rec.Code, got, want)
		}
	}
	// The form keeps the target it was opened with.
	c := newClient(t, srv.Handler())
	if body := c.get("/login?next=/library").Body.String(); !strings.Contains(body, `name="next" value="/library"`) {
		t.Error("login form lost the next parameter")
	}
}

func TestStaticAndHealthSetNoCookies(t *testing.T) {
	h := newTestServer(t).Handler()
	for _, target := range []string{"/healthz", "/static/css/base.css"} {
		if cookies := get(t, h, target).Result().Cookies(); len(cookies) != 0 {
			t.Errorf("GET %s set cookies: %v", target, cookies)
		}
	}
}
