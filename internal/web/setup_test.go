package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
)

// postForm sends a urlencoded form and returns the response.
func postForm(t *testing.T, h http.Handler, target string, form url.Values, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func setupFormValues() url.Values {
	return url.Values{
		"username":         {"founder"},
		"email":            {"founder@example.org"},
		"password":         {"a-very-good-password"},
		"password_confirm": {"a-very-good-password"},
	}
}

// The complete first-run flow: everything redirects to /setup, the form
// creates the first admin, afterwards /setup is locked.
func TestSetupFlow(t *testing.T) {
	srv := newFreshServer(t)
	h := srv.Handler()
	c := newClient(t, h)

	// 1. Before setup every application page leads to /setup.
	for _, target := range []string{"/", "/some/page", "/login"} {
		rec := c.get(target)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
			t.Fatalf("GET %s before setup = %d → %q, want 303 → /setup", target, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Health check and assets stay reachable.
	if rec := c.get("/healthz"); rec.Code != http.StatusOK {
		t.Errorf("healthz before setup = %d", rec.Code)
	}
	if rec := c.get("/static/css/base.css"); rec.Code != http.StatusOK {
		t.Errorf("static asset before setup = %d", rec.Code)
	}

	// 2. The setup form is shown.
	rec := c.get("/setup")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /setup = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Set up FlowShelf", `name="username"`, `name="password"`, `name="password_confirm"`, "Create admin account"} {
		if !strings.Contains(body, want) {
			t.Errorf("setup page is missing %q", want)
		}
	}

	// 3. Invalid input is rejected with messages and creates nothing.
	bad := setupFormValues()
	bad.Set("username", "x")
	bad.Set("password", "short")
	bad.Set("password_confirm", "short")
	rec = c.post("/setup", bad)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid setup = %d, want 422", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "at least 3 characters") || !strings.Contains(rec.Body.String(), "at least 10 characters") {
		t.Error("validation messages missing from the form")
	}
	if strings.Contains(rec.Body.String(), `value="short"`) {
		t.Error("password was echoed back into the form")
	}
	mismatch := setupFormValues()
	mismatch.Set("password_confirm", "something-else-entirely")
	rec = c.post("/setup", mismatch)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "do not match") {
		t.Fatalf("password mismatch = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `value="founder"`) {
		t.Error("username should be kept after a failed attempt")
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 0 {
		t.Fatalf("failed attempts created %d user(s)", n)
	}

	// 4. A valid submission creates an active admin.
	rec = c.post("/setup", setupFormValues())
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("valid setup = %d → %q, want 303 → /", rec.Code, rec.Header().Get("Location"))
	}
	admin, err := srv.users.GetByUsername(context.Background(), "founder")
	if err != nil {
		t.Fatal(err)
	}
	if admin.Role != store.RoleAdmin || admin.Status != store.UserActive {
		t.Errorf("first account = %s/%s, want admin/active", admin.Role, admin.Status)
	}
	if admin.Email == nil || *admin.Email != "founder@example.org" {
		t.Errorf("email not stored: %v", admin.Email)
	}

	// 5. Afterwards /setup is locked for GET and POST.
	if rec := c.get("/setup"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /setup after setup = %d, want 404", rec.Code)
	}
	second := setupFormValues()
	second.Set("username", "intruder")
	if rec := c.post("/setup", second); rec.Code != http.StatusNotFound {
		t.Errorf("POST /setup after setup = %d, want 404", rec.Code)
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 1 {
		t.Errorf("users after locked setup attempt = %d, want 1", n)
	}
}

// A restarted server must notice the existing admin without being told.
func TestSetupStateSurvivesRestart(t *testing.T) {
	first := newFreshServer(t)
	c := newClient(t, first.Handler())
	if rec := c.post("/setup", setupFormValues()); rec.Code != http.StatusSeeOther {
		t.Fatalf("setup = %d", rec.Code)
	}
	restarted := New(first.cfg, first.db, nil)
	if rec := get(t, restarted.Handler(), "/setup"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /setup on restarted server = %d, want 404", rec.Code)
	}
}

// Many simultaneous submissions must yield exactly one admin.
func TestSetupRace(t *testing.T) {
	srv := newFreshServer(t)
	h := srv.Handler()
	const attempts = 6
	codes := make([]int, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			form := setupFormValues()
			form.Set("username", "founder"+string(rune('a'+i)))
			form.Set("email", "")
			c := newClient(t, h)
			codes[i] = c.post("/setup", form).Code
		}(i)
	}
	wg.Wait()

	created := 0
	for _, code := range codes {
		if code == http.StatusSeeOther {
			created++
		}
	}
	if created != 1 {
		t.Errorf("%d submissions succeeded, want exactly 1 (codes %v)", created, codes)
	}
	if n, _ := srv.queries.CountAdmins(context.Background()); n != 1 {
		t.Errorf("admins = %d, want 1", n)
	}
}

func TestOversizedFormIsRejected(t *testing.T) {
	srv := newFreshServer(t)
	c := newClient(t, srv.Handler())
	form := setupFormValues()
	form.Set("email", strings.Repeat("a", maxFormBytes+1))
	rec := c.post("/setup", form)
	if rec.Code == http.StatusSeeOther {
		t.Fatal("oversized form was accepted")
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 0 {
		t.Errorf("oversized form created a user")
	}
}
