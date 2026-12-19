package reposync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/repohost"
)

func TestSourcesStartWithGitHub(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO sync_hosts (kind, name, base_url, created_at) VALUES ('gitea', 'Codeberg', 'https://codeberg.org', 1)`)
	f.exec(`INSERT INTO sync_hosts (kind, name, base_url, created_at) VALUES ('gitlab', 'a GitLab', 'https://gitlab.example.org', 1)`)
	sources, err := f.svc.Sources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, source := range sources {
		names = append(names, source.Name+" ("+source.Kind.Label()+")")
	}
	if got, want := strings.Join(names, ", "), "GitHub (GitHub), a GitLab (GitLab), Codeberg (Forgejo / Gitea)"; got != want {
		t.Errorf("sources: %s, want %s", got, want)
	}
}

func TestConfigureCleansWhatWasTyped(t *testing.T) {
	f := newFixture(t)
	f.host.info = repohost.Info{Name: "factorio-bus", Owner: "lumen", Description: "A main bus", License: "MIT"}
	checked, err := f.svc.Configure(ctx, f.ulli, f.entry, Config{
		SourceID: 1, Repo: " https://github.com/lumen/factorio-bus/releases/tag/v1 ", Mode: Files, Path: "/dist/", Ref: " main ", Interval: 6 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked.Info.License != "MIT" || checked.Source.Name != "GitHub" {
		t.Errorf("checked: %+v", checked)
	}
	state := f.state()
	if state.Repo != "lumen/factorio-bus" || state.Path != "dist" || state.Ref != "main" || state.Mode != Files ||
		state.Interval != 6*time.Hour || state.Source.Kind != repohost.GitHub {
		t.Errorf("state: %+v", state)
	}

	// Releases have neither path nor branch: what was typed is not kept.
	if _, err := f.svc.Configure(ctx, f.ulli, f.entry, Config{SourceID: 1, Repo: "lumen/factorio-bus", Mode: Releases, Path: "dist", Ref: "main", Interval: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if state := f.state(); state.Path != "" || state.Ref != "" || state.Mode != Releases {
		t.Errorf("state: %+v", state)
	}
}

func TestConfigureReportsEveryProblem(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Configure(ctx, f.ulli, f.entry, Config{SourceID: 99, Repo: " ", Mode: "everything", Interval: time.Minute})
	errs := problems(t, err)
	for _, field := range []string{SourceField, RepoField, ModeField, IntervalField} {
		if errs[field] == "" {
			t.Errorf("no problem reported for %s: %v", field, errs)
		}
	}

	_, err = f.svc.Configure(ctx, f.ulli, f.entry, Config{SourceID: 1, Repo: "just-a-name", Mode: Files, Path: "../secrets", Ref: "-x", Interval: time.Hour})
	errs = problems(t, err)
	for _, field := range []string{RepoField, PathField, RefField} {
		if errs[field] == "" {
			t.Errorf("no problem reported for %s: %v", field, errs)
		}
	}
	if !strings.Contains(errs[RepoField], "owner/name") || !strings.Contains(errs[RepoField], "GitHub") {
		t.Errorf("repository problem: %q", errs[RepoField])
	}
	if len(f.host.calls) != 0 {
		t.Errorf("the host was asked about input that cannot be right: %q", f.host.calls)
	}
	if _, ok, _ := f.svc.Of(ctx, f.entry); ok {
		t.Error("a sync was stored despite the problems")
	}
}

func TestConfigureAsksTheHost(t *testing.T) {
	f := newFixture(t)
	cases := map[string]struct {
		err  error
		part string
	}{
		"unknown repository": {repohost.ErrNotFound, "was not found on GitHub"},
		"host down":          {errors.New("dial tcp: connection refused"), "GitHub could not be reached"},
		"rate limit":         {&repohost.RateLimitError{Until: f.clock.Add(time.Hour)}, "answers no more requests"},
	}
	for name, tc := range cases {
		f.host.infoErr = tc.err
		_, err := f.svc.Configure(ctx, f.ulli, f.entry, releases())
		if errs := problems(t, err); !strings.Contains(errs[RepoField], tc.part) || strings.Contains(errs[RepoField], "dial tcp") {
			t.Errorf("%s: %q, want a message with %q", name, errs[RepoField], tc.part)
		}
	}
	if _, ok, _ := f.svc.Of(ctx, f.entry); ok {
		t.Error("a sync was stored for a repository the host does not know")
	}
}

// A form does not wait for ever for a host that never answers; a caller
// who gives up is not told a story about the host.
func TestConfigureDoesNotWaitForASilentHost(t *testing.T) {
	f := newFixture(t)
	f.host.silent = true
	f.svc.ask = 20 * time.Millisecond
	started := time.Now()
	_, err := f.svc.Configure(ctx, f.ulli, f.entry, releases())
	if errs := problems(t, err); errs[RepoField] != "GitHub could not be reached." {
		t.Errorf("problems: %v", errs)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Errorf("waited %s for a host that does not answer", waited)
	}
	if _, ok, _ := f.svc.Of(ctx, f.entry); ok {
		t.Error("a sync was stored although the host never answered")
	}

	f.svc.ask = time.Hour
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.svc.Configure(gone, f.ulli, f.entry, releases()); !errors.Is(err, context.Canceled) {
		t.Errorf("a caller who gave up got %v, want context.Canceled", err)
	}
}

func TestWhoMayConfigure(t *testing.T) {
	f := newFixture(t)
	published := f.draft(f.ulli, "Published bus")
	f.exec(`UPDATE entries SET status = 'published', published_at = 1 WHERE id = ?`, published)
	cases := []struct {
		name    string
		subject authz.Subject
		entry   int64
		want    error
	}{
		{"the owner", f.ulli, f.entry, nil},
		{"a moderator", f.mona, f.entry, nil},
		{"another uploader, own draft unseen", f.olga, f.entry, ErrNotFound},
		{"another uploader, published entry", f.olga, published, ErrForbidden},
		{"a viewer", f.vera, published, ErrForbidden},
		{"a visitor", authz.Subject{}, published, ErrForbidden},
		{"an entry that does not exist", f.mona, 4711, ErrNotFound},
	}
	for _, tc := range cases {
		f.host.calls = nil
		_, err := f.svc.Configure(ctx, tc.subject, tc.entry, releases())
		if !errors.Is(err, tc.want) {
			t.Errorf("configure as %s: %v, want %v", tc.name, err, tc.want)
		}
		if tc.want != nil && len(f.host.calls) != 0 {
			t.Errorf("%s made the server ask the host: %q", tc.name, f.host.calls)
		}
	}
	// Stopping follows the same rule.
	if _, err := f.svc.Configure(ctx, f.ulli, published, releases()); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []authz.Subject{f.olga, f.vera, {}} {
		if err := f.svc.Remove(ctx, subject, published); !errors.Is(err, ErrForbidden) {
			t.Errorf("remove as %+v: %v, want ErrForbidden", subject, err)
		}
	}
	if err := f.svc.Remove(ctx, f.mona, published); err != nil {
		t.Errorf("remove as moderator: %v", err)
	}
	if _, ok, _ := f.svc.Of(ctx, published); ok {
		t.Error("the sync is still there after removing it")
	}
	// Looking a repository up without an entry needs the right to sync.
	if _, err := f.svc.Check(ctx, f.vera, releases()); !errors.Is(err, ErrForbidden) {
		t.Errorf("check as viewer: %v, want ErrForbidden", err)
	}
	if _, err := f.svc.Check(ctx, f.olga, releases()); err != nil {
		t.Errorf("check as uploader: %v", err)
	}
}

func TestChangingTheIntervalKeepsWhatWasSeen(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.publish("101", "v1", "", "bus.zip", "blueprint")
	f.run()
	checked := f.clock

	f.clock = f.clock.Add(2 * time.Hour)
	weekly := releases()
	weekly.Interval = 7 * 24 * time.Hour
	f.follow(weekly)
	state := f.state()
	if state.Status != OK || !state.CheckedAt.Equal(checked) || !state.NextAt.Equal(checked.Add(7*24*time.Hour)) {
		t.Errorf("state: %+v", state)
	}
	// The next check still knows the release.
	f.clock = state.NextAt
	if result := f.run(); result.Changed {
		t.Errorf("result: %+v, want unchanged", result)
	}

	// Another repository starts from nothing, at once.
	other := weekly
	other.Repo = "lumen/other"
	f.follow(other)
	state = f.state()
	if state.Status != Pending || !state.CheckedAt.IsZero() || !state.NextAt.Equal(f.clock) || state.Failures != 0 {
		t.Errorf("state after changing the repository: %+v", state)
	}
	if result := f.run(); !result.Changed {
		t.Errorf("first check of the other repository: %+v, want changed", result)
	}
	if got, want := f.describe(), "v1 (2)[bus.zip=blueprint] v1[bus.zip=blueprint]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
}

func TestSyncGoesWithItsEntry(t *testing.T) {
	f := newFixture(t)
	f.follow(releases())
	f.exec(`DELETE FROM entries WHERE id = ?`, f.entry)
	if n := f.count(`SELECT COUNT(*) FROM entry_sync`); n != 0 {
		t.Errorf("%d syncs left after deleting the entry", n)
	}
}

// TestAgainstAGitHubShapedAPI runs a check through the real client, with
// a local server answering like GitHub Enterprise does.
func TestAgainstAGitHubShapedAPI(t *testing.T) {
	f := newFixture(t)
	const asset = "the real blueprint"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/repos/lumen/factorio-bus":
			json.NewEncoder(w).Encode(map[string]any{"name": "factorio-bus", "owner": map[string]string{"login": "lumen"}, "default_branch": "main"})
		case "/api/v3/repos/lumen/factorio-bus/releases/latest":
			if r.Header.Get("If-None-Match") == `"r1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"r1"`)
			json.NewEncoder(w).Encode(map[string]any{
				"id": 7, "tag_name": "v3.0", "name": "Three", "body": "Rewritten.", "published_at": "2020-01-01T00:00:00Z",
				"assets": []map[string]any{{"id": 1, "name": "bus.zip", "size": len(asset), "url": server.URL + "/api/v3/repos/lumen/factorio-bus/releases/assets/1"}},
			})
		case "/api/v3/repos/lumen/factorio-bus/releases/assets/1":
			w.Write([]byte(asset))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	f.exec(`INSERT INTO sync_hosts (id, kind, name, base_url, created_at) VALUES (2, 'github', 'Work GitHub', ?, 1)`, server.URL)
	f.svc.UseHosts(func(source Source, token string) (repohost.Host, error) {
		return repohost.New(repohost.Options{Kind: source.Kind, BaseURL: source.BaseURL, Token: token, UserAgent: "FlowShelf-test"})
	})

	checked, err := f.svc.Configure(ctx, f.ulli, f.entry, Config{SourceID: 2, Repo: server.URL + "/lumen/factorio-bus", Mode: Releases, Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if checked.Info.Name != "factorio-bus" || checked.Info.Owner != "lumen" {
		t.Errorf("info: %+v", checked.Info)
	}
	if result := f.run(); !result.Changed {
		t.Fatalf("result: %+v (%s)", result, f.state().Message)
	}
	if got, want := f.describe(), "v3.0[bus.zip="+asset+"]"; got != want {
		t.Errorf("versions: %s, want %s", got, want)
	}
	if got := f.versions()[0].Changelog; got != "Rewritten." {
		t.Errorf("changelog: %q", got)
	}
	f.clock = f.clock.Add(time.Hour)
	if result := f.run(); result.Changed || result.Status != OK {
		t.Errorf("second check: %+v, want ok and unchanged", result)
	}
	f.tidy()
}
