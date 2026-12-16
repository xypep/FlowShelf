package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/auth"
	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/ratelimit"
	"github.com/xypep/flowshelf/internal/store"
)

// testClock lets a test move time forward for every limiter of a server.
type testClock struct{ t time.Time }

func (c *testClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func controlTime(srv *Server) *testClock {
	clock := &testClock{t: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	for _, limiter := range srv.limits.all() {
		limiter.Now = func() time.Time { return clock.t }
	}
	return clock
}

func wrongLogin(c *client, username string) *httptest.ResponseRecorder {
	return c.post("/login", url.Values{"username": {username}, "password": {"not-the-password"}})
}

func retryAfter(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || seconds <= 0 {
		t.Fatalf("Retry-After = %q, want a positive number of seconds", rec.Header().Get("Retry-After"))
	}
	return seconds
}

// ---- Sign-in ---------------------------------------------------------------

func TestLoginLimitPerAccount(t *testing.T) {
	srv := newTestServer(t)
	clock := controlTime(srv)
	c := newClient(t, srv.Handler())

	for i := 1; i <= 5; i++ {
		if rec := wrongLogin(c, adminName); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, rec.Code)
		}
	}
	rec := wrongLogin(c, adminName)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt = %d, want 429", rec.Code)
	}
	if seconds := retryAfter(t, rec); seconds != 60 {
		t.Errorf("Retry-After = %d, want 60", seconds)
	}
	if !strings.Contains(rec.Body.String(), "Too many sign-in attempts. Try again in 1 minute.") {
		t.Error("the sign-in form does not explain the limit")
	}

	// While limited, even the right password is not checked. Spelling the
	// name differently does not help either.
	for _, name := range []string{adminName, strings.ToUpper(adminName)} {
		rec = c.post("/login", url.Values{"username": {name}, "password": {adminPassword}})
		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("correct password for %q while limited = %d, want 429", name, rec.Code)
		}
	}
	if n, _ := srv.queries.CountUserSessions(context.Background(), userByName(t, srv, adminName).ID); n != 0 {
		t.Error("a session was created while the limit was active")
	}

	// Other accounts from the same address are not affected …
	addUser(t, srv, "ada", store.RoleViewer, store.UserActive)
	newClient(t, srv.Handler()).login("ada", adminPassword)
	// … and the member can still sign in from somewhere else: nobody can
	// lock them out by guessing.
	elsewhere := newClient(t, srv.Handler())
	elsewhere.remoteAddr = "198.51.100.7:40000"
	elsewhere.login(adminName, adminPassword)

	// After the wait the door opens again.
	clock.advance(time.Minute)
	c.login(adminName, adminPassword)
}

func TestSuccessfulLoginClearsTheAccountCounter(t *testing.T) {
	srv := newTestServer(t)
	controlTime(srv)
	c := newClient(t, srv.Handler())
	for range 4 {
		wrongLogin(c, adminName)
	}
	c.login(adminName, adminPassword)
	c.post("/logout", nil)
	for i := 1; i <= 4; i++ {
		if rec := wrongLogin(c, adminName); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d after a successful sign-in = %d, want 401", i, rec.Code)
		}
	}
}

func TestLoginLimitPerAddress(t *testing.T) {
	srv := newTestServer(t)
	clock := controlTime(srv)
	c := newClient(t, srv.Handler())

	// Trying many different names is stopped by the per-address budget.
	for i := 1; i <= 20; i++ {
		if rec := wrongLogin(c, fmt.Sprintf("guess%d", i)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, rec.Code)
		}
	}
	rec := wrongLogin(c, "guess21")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("21st attempt = %d, want 429", rec.Code)
	}
	if seconds := retryAfter(t, rec); seconds != 30 {
		t.Errorf("Retry-After = %d, want 30", seconds)
	}
	// A successful sign-in must not buy fresh guesses for the address.
	if rec := c.post("/login", url.Values{"username": {adminName}, "password": {adminPassword}}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("sign-in from a limited address = %d, want 429", rec.Code)
	}
	// Other addresses are unaffected.
	other := newClient(t, srv.Handler())
	other.remoteAddr = "198.51.100.7:40000"
	other.login(adminName, adminPassword)

	clock.advance(30 * time.Second)
	if rec := wrongLogin(c, "guess22"); rec.Code != http.StatusUnauthorized {
		t.Errorf("after waiting = %d, want 401", rec.Code)
	}
	// Reading the sign-in page is never limited.
	for range 30 {
		if rec := c.get("/login"); rec.Code != http.StatusOK {
			t.Fatalf("GET /login = %d", rec.Code)
		}
	}
}

// ---- Registration ----------------------------------------------------------

func TestRegistrationLimit(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	clock := controlTime(srv)
	c := newClient(t, srv.Handler())

	for i := 1; i <= 10; i++ {
		rec := c.post("/register", signupValues(fmt.Sprintf("bot%d", i)))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("registration %d = %d, want 303", i, rec.Code)
		}
	}
	rec := c.post("/register", signupValues("bot11"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th registration = %d, want 429", rec.Code)
	}
	if seconds := retryAfter(t, rec); seconds != 360 {
		t.Errorf("Retry-After = %d, want 360", seconds)
	}
	if !strings.Contains(rec.Body.String(), "Too many requests") {
		t.Error("429 page missing")
	}
	if n, _ := srv.queries.CountUsers(context.Background()); n != 11 { // admin + 10
		t.Errorf("accounts = %d, want 11", n)
	}

	// The form itself stays readable, other addresses can still sign up.
	if rec := c.get("/register"); rec.Code != http.StatusOK {
		t.Errorf("GET /register while limited = %d", rec.Code)
	}
	other := newClient(t, srv.Handler())
	other.remoteAddr = "198.51.100.7:40000"
	if rec := other.post("/register", signupValues("human")); rec.Code != http.StatusSeeOther {
		t.Errorf("registration from another address = %d", rec.Code)
	}

	clock.advance(6 * time.Minute)
	if rec := c.post("/register", signupValues("bot12")); rec.Code != http.StatusSeeOther {
		t.Errorf("registration after waiting = %d", rec.Code)
	}
}

func TestInvalidRegistrationsCountTowardsTheLimit(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	controlTime(srv)
	c := newClient(t, srv.Handler())
	for range 10 {
		c.post("/register", signupValues("x")) // too short → 422
	}
	if rec := c.post("/register", signupValues("valid-name")); rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
}

func TestHoneypotStopsRegistration(t *testing.T) {
	for _, mode := range []config.Registration{config.RegistrationApproval, config.RegistrationInvite} {
		srv := newTestServer(t, withMode(mode))
		form := signupValues("spambot")
		if mode.InviteRequired() {
			link := createInvite(t, adminClient(t, srv), store.RoleViewer)
			form.Set("invite", strings.TrimPrefix(link, "/invite/"))
		}
		bot := newClient(t, srv.Handler())

		filled := url.Values{}
		for k, v := range form {
			filled[k] = v
		}
		filled.Set("website", "https://spam.example")
		rec := bot.post("/register", filled)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: honeypot filled = %d, want 422", mode, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "That did not work") {
			t.Errorf("%s: no message for a rejected registration", mode)
		}
		if strings.Contains(rec.Body.String(), "spam.example") {
			t.Errorf("%s: honeypot value echoed back", mode)
		}
		if _, err := srv.users.GetByUsername(context.Background(), "spambot"); err == nil {
			t.Fatalf("%s: account was created although the honeypot was filled", mode)
		}

		// The very same form without the hidden field goes through – the
		// invite was not used up by the rejected attempt.
		if rec := bot.post("/register", form); rec.Code != http.StatusSeeOther {
			t.Errorf("%s: clean registration = %d, want 303", mode, rec.Code)
		}
	}
}

func TestRegisterFormContainsHiddenHoneypot(t *testing.T) {
	srv := newTestServer(t, withMode(config.RegistrationApproval))
	body := get(t, srv.Handler(), "/register").Body.String()
	for _, want := range []string{`class="hp-field" aria-hidden="true"`, `name="website"`, `tabindex="-1"`, `autocomplete="off"`} {
		if !strings.Contains(body, want) {
			t.Errorf("register form lacks %s", want)
		}
	}
}

// ---- Comments and uploads --------------------------------------------------

// The limits for comments and uploads are enforced by the same middleware
// that guards any route they are attached to.
func TestCommentAndUploadLimits(t *testing.T) {
	srv := newTestServer(t)
	clock := controlTime(srv)
	ada := addUser(t, srv, "ada", store.RoleUploader, store.UserActive)
	bob := addUser(t, srv, "bob", store.RoleUploader, store.UserActive)
	roles, _ := srv.queries.ListRoles(context.Background())
	asMember := func(userID int64) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		return withIdentity(r, &auth.Identity{User: store.User{ID: userID}, Role: roles[0]})
	}

	cases := []struct {
		name    string
		limiter *ratelimit.Limiter
		budget  int
		regain  time.Duration // time until one more is allowed
	}{
		{"comments", srv.limits.comments, 10, 6 * time.Second},
		{"uploads", srv.limits.uploads, 60, time.Second},
	}
	for _, tc := range cases {
		served := 0
		h := srv.rateLimit(tc.limiter, srv.keyByVisitor)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			served++
			w.WriteHeader(http.StatusCreated)
		}))
		send := func(userID int64) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, asMember(userID))
			return rec
		}
		for i := 1; i <= tc.budget; i++ {
			if rec := send(ada.ID); rec.Code != http.StatusCreated {
				t.Fatalf("%s: request %d = %d, want 201", tc.name, i, rec.Code)
			}
		}
		rec := send(ada.ID)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("%s: request %d = %d, want 429", tc.name, tc.budget+1, rec.Code)
		}
		if seconds := retryAfter(t, rec); seconds != int(tc.regain.Seconds()) {
			t.Errorf("%s: Retry-After = %d, want %d", tc.name, seconds, int(tc.regain.Seconds()))
		}
		if served != tc.budget {
			t.Errorf("%s: handler ran %d times, want %d", tc.name, served, tc.budget)
		}
		// Another member behind the same address has their own budget.
		if rec := send(bob.ID); rec.Code != http.StatusCreated {
			t.Errorf("%s: other member = %d, want 201", tc.name, rec.Code)
		}
		clock.advance(tc.regain)
		if rec := send(ada.ID); rec.Code != http.StatusCreated {
			t.Errorf("%s: after waiting = %d, want 201", tc.name, rec.Code)
		}
	}
}

// ---- Helpers ---------------------------------------------------------------

func TestClientIP(t *testing.T) {
	cases := []struct {
		name       string
		trustProxy bool
		remote     string
		forwarded  []string
		want       string
	}{
		{"direct IPv4", false, "203.0.113.9:5123", nil, "203.0.113.9"},
		{"direct, forged header is ignored", false, "203.0.113.9:5123", []string{"10.0.0.1"}, "203.0.113.9"},
		{"IPv6 is reduced to its /64", false, "[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:443", nil, "2001:db8:1:2::/64"},
		{"same /64, other host", false, "[2001:db8:1:2::1]:443", nil, "2001:db8:1:2::/64"},
		{"IPv4-mapped IPv6", false, "[::ffff:203.0.113.9]:80", nil, "203.0.113.9"},
		{"proxy: forwarded address", true, "172.18.0.2:3000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"proxy: only the last entry counts", true, "172.18.0.2:3000", []string{"1.2.3.4, 203.0.113.9"}, "203.0.113.9"},
		{"proxy: last header line counts", true, "172.18.0.2:3000", []string{"1.2.3.4", "203.0.113.9"}, "203.0.113.9"},
		{"proxy: no header", true, "172.18.0.2:3000", nil, "172.18.0.2"},
		{"proxy: garbage header", true, "172.18.0.2:3000", []string{"not-an-address"}, "172.18.0.2"},
		{"proxy: forwarded IPv6", true, "172.18.0.2:3000", []string{"2001:db8:9:9::5"}, "2001:db8:9:9::/64"},
		{"no port", false, "203.0.113.9", nil, "203.0.113.9"},
	}
	for _, tc := range cases {
		srv := &Server{cfg: config.Config{TrustProxy: tc.trustProxy}}
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		for _, v := range tc.forwarded {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := srv.clientIP(r); got != tc.want {
			t.Errorf("%s: clientIP = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestForgedForwardedHeaderDoesNotResetTheLimit(t *testing.T) {
	srv := newTestServer(t) // trust_proxy is off
	controlTime(srv)
	c := newClient(t, srv.Handler())
	for i := range 5 {
		c.post("/login", url.Values{"username": {adminName}, "password": {"nope-nope-nope"}},
			"X-Forwarded-For", fmt.Sprintf("10.0.0.%d", i))
	}
	rec := c.post("/login", url.Values{"username": {adminName}, "password": {"nope-nope-nope"}}, "X-Forwarded-For", "10.9.9.9")
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429: a client-supplied header must not buy a new budget", rec.Code)
	}
}

func TestWaitText(t *testing.T) {
	cases := map[time.Duration]string{
		0:                       "1 second",
		900 * time.Millisecond:  "1 second",
		1500 * time.Millisecond: "2 seconds",
		59 * time.Second:        "59 seconds",
		time.Minute:             "1 minute",
		61 * time.Second:        "2 minutes",
		6 * time.Minute:         "6 minutes",
	}
	for d, want := range cases {
		if got := waitText(d); got != want {
			t.Errorf("waitText(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestHousekeepingSweepsLimiters(t *testing.T) {
	srv := newTestServer(t)
	clock := controlTime(srv)
	c := newClient(t, srv.Handler())
	wrongLogin(c, adminName)
	if srv.limits.loginIP.Len() != 1 || srv.limits.loginAccount.Len() != 1 {
		t.Fatal("attempt was not recorded")
	}
	clock.advance(time.Hour)
	srv.housekeeping(context.Background())
	if srv.limits.loginIP.Len() != 0 || srv.limits.loginAccount.Len() != 0 {
		t.Error("housekeeping kept limiter entries that are no longer needed")
	}
}
