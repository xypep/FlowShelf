package web

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/suggestions"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

// staffOnly says who may use a writing route beyond its own checks:
// everything under /settings is the admin's, and so are pinning and the
// decisions on suggestions; the queue, hiding and the verified mark belong
// to moderators. Found by walking the router, so new routes are covered.
func staffOnly(route string) (admin, moderator bool) {
	_, path, _ := strings.Cut(route, " ")
	switch {
	case strings.HasPrefix(path, "/settings/"),
		path == "/e/1/pin",
		regexp.MustCompile(`^/suggestions/1/(accept|decline|delete)$`).MatchString(path):
		return true, false
	case path == "/moderation/resolve", path == "/e/1/hide", path == "/e/1/verify":
		return false, true
	}
	return false, false
}

// Writing routes of the staff refuse everybody below them, whatever is sent.
func TestStaffWritesAreClosedToOthers(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	entryWithFile(t, signedIn(t, srv, "ulli"), srv, games, "Open", "public", "publish", false, "open.txt", "open")
	admins, moderators := 0, 0
	for _, name := range []string{"vera", "ulli", "mona"} {
		c := signedIn(t, srv, name)
		token := c.csrf()
		for _, route := range writingRoutes(t, srv) {
			admin, moderator := staffOnly(route)
			if !admin && !(moderator && name != "mona") {
				continue
			}
			if name == "vera" {
				if admin {
					admins++
				} else {
					moderators++
				}
			}
			method, target, _ := strings.Cut(route, " ")
			if code := c.request(method, target, url.Values{csrfField: {token}}, "X-CSRF-Token", token); code != http.StatusForbidden {
				t.Errorf("%s: %s = %d, want 403", name, route, code)
			}
		}
	}
	// The walk must have found them: a renamed prefix would empty the test.
	if admins < 25 || moderators != 3 {
		t.Errorf("found %d admin and %d moderator routes", admins, moderators)
	}
}

// Every answer of the server, pages, files, data, refusals and errors,
// carries the hardening headers.
func TestEveryResponseCarriesTheSecurityHeaders(t *testing.T) {
	srv, clients, _ := reviewInstance(t, true)
	routes, _ := srv.Handler().(chi.Routes)
	param := regexp.MustCompile(`\{[^}]+\}`)
	var targets []string
	chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet {
			targets = append(targets, strings.ReplaceAll(param.ReplaceAllString(route, "1"), "*", "x"))
		}
		return nil
	})
	targets = append(targets, static.Prefix+"css/base.css", "/no-such-page", "/e/999999")
	for _, who := range []string{"visitor", "vera", adminName} {
		for _, target := range targets {
			rec := clients[who].get(target)
			h := rec.Header()
			if h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'") ||
				h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "same-origin" {
				t.Errorf("%s GET %s (%d): headers %v", who, target, rec.Code, h)
			}
			if rec.Code >= 400 && strings.Contains(rec.Body.String(), "goroutine ") {
				t.Errorf("%s GET %s: error page with internal details", who, target)
			}
			if rec.Code == http.StatusOK && h.Get("Content-Type") == "" {
				t.Errorf("%s GET %s: no Content-Type", who, target)
			}
		}
	}
}

// lockedBuffer collects log output written from several goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Passwords, invite codes, session cookies, CSRF tokens and access tokens
// never reach the log, whatever the outcome of a request.
func TestLogsHoldNoSecrets(t *testing.T) {
	srv := newTestServer(t)
	var logs lockedBuffer
	srv.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cast(t, srv)
	host := useFakeRepoHost(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)

	var secrets []string
	visitor := newClient(t, srv.Handler())
	// Signing in, wrong and right.
	visitor.post("/login", url.Values{"username": {adminName}, "password": {"wrong-but-secret-guess"}})
	secrets = append(secrets, "wrong-but-secret-guess", adminPassword)
	admin := adminClient(t, srv)
	for _, c := range admin.cookies {
		secrets = append(secrets, c.Value)
	}
	secrets = append(secrets, admin.csrf())
	// An invite: made, opened, used, opened again; a wrong code.
	link := createInvite(t, admin, store.RoleUploader)
	code := strings.TrimPrefix(link, "/invite/")
	secrets = append(secrets, code)
	newcomer := newClient(t, srv.Handler())
	newcomer.get(link)
	form := signupValues("newcomer")
	form.Set("invite", code)
	newcomer.post("/register", form)
	secrets = append(secrets, form.Get("password"))
	newClient(t, srv.Handler()).get(link)
	newClient(t, srv.Handler()).get("/invite/also-a-secret-looking-code")
	secrets = append(secrets, "also-a-secret-looking-code")
	// The instance export with a wrong password.
	admin.post(templates.InstanceExportPath, url.Values{"password": {"export-secret-guess"}})
	secrets = append(secrets, "export-secret-guess")
	// A repository synced with an access token, checked in the background.
	entry := addEntry(t, srv, "ulli", games, "Private bus", store.EntryPublic, false)
	const accessToken = "ghp_TheAccessTokenNoLogMayHold0123456789"
	secrets = append(secrets, accessToken)
	if _, err := srv.sync.Configure(context.Background(), subjectOf(t, srv, "ulli"), entry, reposync.Config{
		SourceID: 1, Repo: "lumen/factorio-bus", Mode: reposync.Releases, Interval: reposync.DefaultInterval, Token: accessToken,
	}); err != nil {
		t.Fatal(err)
	}
	host.publish("101", "v1.0.0", "First.", "bus.zip", "blueprint")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.RunBackground(ctx)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for syncStatus(t, srv, entry) != reposync.OK {
		if time.Now().After(deadline) {
			t.Fatal("the sync did not run")
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done

	out := logs.String()
	if !strings.Contains(out, "route=/invite/{token}") || !strings.Contains(out, "login failed") && !strings.Contains(out, "route=/login") {
		t.Fatalf("the log misses the requests it should describe:\n%s", out)
	}
	for _, secret := range secrets {
		if secret != "" && strings.Contains(out, secret) {
			t.Errorf("the log holds the secret %q", secret)
		}
	}
}

// Reports and category suggestions reach the staff: each member has a
// budget of 20 an hour for both together, apart from the comments. (Open
// suggestions are capped as well; tries beyond that cap still count.)
func TestReportsAndSuggestionsAreRateLimited(t *testing.T) {
	_, clients, _ := reviewInstance(t, false)
	vera := clients["vera"]
	for i := 1; i <= 20; i++ {
		rec := vera.post("/suggestions", url.Values{
			suggestions.NameField: {fmt.Sprintf("Game %d", i)}, suggestions.ParentField: {"1"}, suggestions.ReasonField: {"For players."},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("suggestion %d: status %d", i, rec.Code)
		}
	}
	if rec := vera.post("/e/1/report", url.Values{"reason": {"spam"}}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("report beyond the budget: status %d", rec.Code)
	}
	if rec := vera.post("/suggestions", url.Values{
		suggestions.NameField: {"One more"}, suggestions.ParentField: {"1"}, suggestions.ReasonField: {"Again."},
	}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("suggestion beyond the budget: status %d", rec.Code)
	}
	// Comments have their own budget; others have theirs.
	if rec := vera.post("/e/1/comments", url.Values{"body": {"Still here"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("comment: status %d", rec.Code)
	}
	if rec := clients["olga"].post("/e/1/report", url.Values{"reason": {"spam"}}); rec.Code == http.StatusTooManyRequests {
		t.Error("another member's report was refused")
	}
}
