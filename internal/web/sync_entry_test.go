package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/reposync"
	"github.com/xypep/flowshelf/internal/store"
)

// syncSetup is a server with the usual accounts, a category and a fake
// repository host.
func syncSetup(t *testing.T, mutate ...func(*config.Config)) (*Server, *fakeRepoHost, int64) {
	t.Helper()
	srv := newTestServer(t, mutate...)
	cast(t, srv)
	host := useFakeRepoHost(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	return srv, host, games
}

// repoForm is a valid "From repository" form.
func repoForm(category int64) url.Values {
	return url.Values{
		"category": {strconv.FormatInt(category, 10)}, "source": {"1"}, "repo": {"lumen/factorio-bus"},
		"mode": {"releases"}, "interval": {"86400"},
	}
}

// runSync does what the scheduler would do for one entry.
func runSync(t *testing.T, srv *Server, entry int64) reposync.Result {
	t.Helper()
	result, err := srv.sync.Run(context.Background(), entry)
	if err != nil {
		t.Fatalf("run sync of entry %d: %v", entry, err)
	}
	return result
}

func lacks(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s lacks %s", what, want)
		}
	}
}

func shows(t *testing.T, what, body string, bads ...string) {
	t.Helper()
	for _, bad := range bads {
		if strings.Contains(body, bad) {
			t.Errorf("%s shows %s", what, bad)
		}
	}
}

// ---- New entry from a repository ------------------------------------------

// The new-entry page offers both ways to those who may sync, and only the
// upload to an instance where members of that role may not.
func TestNewEntryOffersTheRepositoryTab(t *testing.T) {
	srv, _, _ := syncSetup(t)
	tabs := `<nav class="segmented" aria-label="How to add the entry">`
	body := signedIn(t, srv, "ulli").get("/entries/new").Body.String()
	lacks(t, "the upload page", body, tabs,
		`<a class="segment" href="/entries/new" aria-current="page">Upload</a>`,
		`<a class="segment" href="/entries/new/repository">From repository</a>`)

	body = signedIn(t, srv, "ulli").get("/entries/new/repository").Body.String()
	lacks(t, "the repository tab", body, `<h1>New entry</h1>`,
		`<a class="segment" href="/entries/new/repository" aria-current="page">From repository</a>`,
		`<h2 class="panel-title">Follow a repository</h2>`,
		`<option value="" selected>Choose a category</option>`,
		`<option value="1" selected>GitHub</option>`,
		`name="repo"`, `placeholder="owner/name"`,
		`<input class="visually-hidden" type="radio" name="mode" value="releases" checked>`,
		`<input class="visually-hidden" type="radio" name="mode" value="files">`,
		`<option value="3600">Every hour</option>`,
		`<option value="86400" selected>Once a day</option>`,
		`<option value="604800">Once a week</option>`,
		`type="password"`, `name="token"`,
		// Not "off": browsers fill a saved sign-in password into password
		// fields regardless, and it would be stored and sent out as a token.
		`autocomplete="new-password"`,
		`<button class="btn btn-primary" type="submit">Create draft from repository</button>`)
	shows(t, "the repository tab", body, "Remove the stored access token", "Sync is paused")

	// The category of the link is preselected.
	body = signedIn(t, srv, "ulli").get("/entries/new/repository?category=1").Body.String()
	lacks(t, "the tab with a category", body, `<option value="1" selected>Games</option>`)
	shows(t, "the tab with a category", body, "Choose a category</option>")
}

func TestRepositoryTabNeedsUploadRights(t *testing.T) {
	srv, _, games := syncSetup(t)
	if rec := signedIn(t, srv, "vera").get("/entries/new/repository"); rec.Code != http.StatusForbidden {
		t.Errorf("viewer GET = %d, want 403", rec.Code)
	}
	if rec := signedIn(t, srv, "vera").post("/entries/new/repository", repoForm(games)); rec.Code != http.StatusForbidden {
		t.Errorf("viewer POST = %d, want 403", rec.Code)
	}
	visitor := newClient(t, srv.Handler())
	if rec := visitor.get("/entries/new/repository"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("visitor GET = %d to %q, want the sign-in page", rec.Code, rec.Header().Get("Location"))
	}
	if rec := visitor.post("/entries/new/repository", repoForm(games)); rec.Code != http.StatusUnauthorized {
		t.Errorf("visitor POST = %d, want 401", rec.Code)
	}
	if n := countEntries(t, srv); n != 0 {
		t.Errorf("%d entries were created", n)
	}
	// A viewer gets no tab that leads nowhere... and no upload page at all.
	if rec := signedIn(t, srv, "vera").get("/entries/new"); rec.Code != http.StatusForbidden {
		t.Errorf("viewer on the upload page = %d, want 403", rec.Code)
	}
}

// The draft takes what the host says about the repository, stays private
// and unpublished, and its files arrive with the first check.
func TestCreateDraftFromRepository(t *testing.T) {
	srv, host, games := syncSetup(t)
	host.publish("101", "v1.4.2", "Fixes the balancer.", "bus.zip", "blueprint")
	ulli := signedIn(t, srv, "ulli")
	form := repoForm(games)
	form.Set("repo", "https://github.com/lumen/factorio-bus")
	form.Set("token", "ghp_secretsecretsecret")
	rec := ulli.post("/entries/new/repository", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create: status %d\n%s", rec.Code, rec.Body.String())
	}
	id := lastEntryID(t, srv)
	if got := rec.Header().Get("Location"); got != entryURL(id, "") {
		t.Fatalf("redirected to %q, want the entry", got)
	}
	var title, description, author, source, license, visibility, status string
	var published *int64
	err := srv.db.QueryRow(`SELECT title, description, original_author, source_url, license, visibility, status, published_at FROM entries WHERE id = ?`, id).
		Scan(&title, &description, &author, &source, &license, &visibility, &status, &published)
	if err != nil {
		t.Fatal(err)
	}
	// It needed a token, so it is private: the draft does not link to it.
	if title != "factorio-bus" || description != "A main bus that scales." || author != "lumen" || source != "" || license != "MIT" {
		t.Errorf("draft: title %q, description %q, author %q, source %q, license %q", title, description, author, source, license)
	}
	if visibility != string(store.EntryPrivate) || status != string(store.EntryDraft) || published != nil {
		t.Errorf("draft: visibility %q, status %q, published %v; want a private draft", visibility, status, published)
	}
	state, ok, err := srv.sync.Of(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("sync of the draft: %v (configured: %v)", err, ok)
	}
	if state.Repo != "lumen/factorio-bus" || state.Mode != reposync.Releases || !state.HasToken || state.Status != reposync.Pending {
		t.Errorf("sync: %+v", state)
	}
	// The token is stored sealed, never as typed.
	var sealed []byte
	if err := srv.db.QueryRow(`SELECT token FROM entry_sync WHERE entry_id = ?`, id).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if len(sealed) == 0 || strings.Contains(string(sealed), "ghp_secretsecretsecret") {
		t.Error("the token is not stored sealed")
	}

	page := ulli.get(entryURL(id, "")).Body.String()
	lacks(t, "the draft", page, "Draft created. Its files are being fetched from the repository.",
		"Synced from GitHub · lumen/factorio-bus · not checked yet",
		`<a class="btn btn-secondary" href="`+entryURL(id, "sync")+`">Sync settings</a>`)
	shows(t, "the draft", page, "ghp_secretsecretsecret")

	if result := runSync(t, srv, id); result.Status != reposync.OK || !result.Changed {
		t.Fatalf("first check: %+v", result)
	}
	page = ulli.get(entryURL(id, "")).Body.String()
	lacks(t, "the draft after the check", page, "bus.zip", "v1.4.2", "Synced from GitHub · lumen/factorio-bus · checked ")
	host.mu.Lock()
	last := host.tokens[len(host.tokens)-1]
	host.mu.Unlock()
	if last != "ghp_secretsecretsecret" {
		t.Errorf("the check went out with token %q", last)
	}
}

// A draft from a public repository links to it; one from a host that
// names an address no entry would take stays without a link.
func TestDraftFromAPublicRepositoryLinksToIt(t *testing.T) {
	srv, host, games := syncSetup(t)
	ulli := signedIn(t, srv, "ulli")
	source := func() string {
		t.Helper()
		if rec := ulli.post("/entries/new/repository", repoForm(games)); rec.Code != http.StatusSeeOther {
			t.Fatalf("create: status %d", rec.Code)
		}
		var link string
		if err := srv.db.QueryRow(`SELECT source_url FROM entries WHERE id = ?`, lastEntryID(t, srv)).Scan(&link); err != nil {
			t.Fatal(err)
		}
		return link
	}
	if got := source(); got != "https://github.com/lumen/factorio-bus" {
		t.Errorf("source of the draft is %q", got)
	}
	host.mu.Lock()
	host.info.URL = "javascript:alert(1)"
	host.mu.Unlock()
	if got := source(); got != "" {
		t.Errorf("source of the draft is %q, want none for an address that is no web link", got)
	}
}

// What does not fit comes back with the form as typed; the token is never
// written into a page.
func TestRepositoryFormShowsProblems(t *testing.T) {
	srv, host, games := syncSetup(t)
	ulli := signedIn(t, srv, "ulli")

	form := repoForm(games)
	form.Set("repo", "not a repository")
	form.Set("mode", "files")
	form.Set("path", "../etc")
	form.Set("interval", "60")
	form.Set("token", "ghp_secretsecretsecret")
	form.Del("category")
	rec := ulli.post("/entries/new/repository", form)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	lacks(t, "the rejected form", body, "The draft was not created", "Choose a category.",
		"Name the repository as owner/name, or paste its address on GitHub.",
		"Name a file or folder inside the repository, for example dist/plugin.zip.",
		"Choose how often to check.", `value="not a repository"`, `value="../etc"`,
		`<input class="visually-hidden" type="radio" name="mode" value="files" checked>`)
	shows(t, "the rejected form", body, "ghp_secretsecretsecret")

	// A repository the host does not know: said at once, at the field.
	host.mu.Lock()
	host.missing = true
	host.mu.Unlock()
	rec = ulli.post("/entries/new/repository", repoForm(games))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown repository: status %d, want 422", rec.Code)
	}
	lacks(t, "the form for an unknown repository", rec.Body.String(),
		"The repository was not found on GitHub. It may be private, renamed or removed. A private repository needs an access token.",
		`value="lumen/factorio-bus"`)
	if n := countEntries(t, srv); n != 0 {
		t.Errorf("%d entries were created from rejected forms", n)
	}

	// A source that does not exist, a mode nobody offers.
	host.mu.Lock()
	host.missing = false
	host.mu.Unlock()
	form = repoForm(games)
	form.Set("source", "99")
	form.Set("mode", "everything")
	rec = ulli.post("/entries/new/repository", form)
	lacks(t, "the form with made-up choices", rec.Body.String(),
		"Choose where the repository is hosted.", "Choose what to follow: releases or files.")
	if rec.Code != http.StatusUnprocessableEntity || countEntries(t, srv) != 0 {
		t.Errorf("made-up choices: status %d, %d entries", rec.Code, countEntries(t, srv))
	}
}

// A category the member may not see is not a category to file in.
func TestRepositoryFormKeepsToVisibleCategories(t *testing.T) {
	srv, _, _ := syncSetup(t)
	staff := addCategory(t, srv, 0, "Staff", store.CategoryRoles, store.RoleModerator)
	ulli := signedIn(t, srv, "ulli")
	if body := ulli.get("/entries/new/repository").Body.String(); strings.Contains(body, ">Staff<") {
		t.Error("the form offers a category the member may not see")
	}
	rec := ulli.post("/entries/new/repository", repoForm(staff))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Choose a category.") {
		t.Errorf("hidden category: status %d", rec.Code)
	}
	if n := countEntries(t, srv); n != 0 {
		t.Errorf("%d entries were created in a hidden category", n)
	}
}

func TestRepositoryTabEmptyStates(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	useFakeRepoHost(t, srv)
	body := signedIn(t, srv, "ulli").get("/entries/new/repository").Body.String()
	lacks(t, "the tab without categories", body, `<h2>No categories yet</h2>`, "An admin has to set them up first.")
	shows(t, "the tab without categories", body, `name="repo"`)
	body = adminClient(t, srv).get("/entries/new/repository").Body.String()
	lacks(t, "the admin's tab without categories", body, `<a class="btn btn-primary" href="/settings/categories">Create category</a>`)

	addCategory(t, srv, 0, "Games", store.CategoryInherit)
	sqlExec(t, srv, `DELETE FROM sync_hosts`)
	body = signedIn(t, srv, "ulli").get("/entries/new/repository").Body.String()
	lacks(t, "the tab without sources", body, `<h2>No sync sources</h2>`,
		`<a class="btn btn-secondary" href="/entries/new">Upload files</a>`)
	shows(t, "the tab without sources", body, `name="repo"`)
	body = adminClient(t, srv).get("/entries/new/repository").Body.String()
	lacks(t, "the admin's tab without sources", body, `<a class="btn btn-primary" href="/settings/sync">Add source</a>`)
}

// ---- Sync settings of an entry --------------------------------------------

func TestSyncSettingsOfAnEntry(t *testing.T) {
	srv, host, games := syncSetup(t)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, true)
	ulli := signedIn(t, srv, "ulli")
	path := entryURL(entry, "sync")

	// Not synced yet: the form to start, nothing to stop.
	body := ulli.get(path).Body.String()
	lacks(t, "the page of an entry without sync", body, `<h1>Sync settings</h1>`, `<p class="page-sub">Factorio bus</p>`,
		`<h2 class="panel-title">Follow a repository</h2>`,
		`<button class="btn btn-primary" type="submit">Start syncing</button>`)
	shows(t, "the page of an entry without sync", body, "Stop syncing", "Check now", `id="sync-state-h"`, `name="category"`)
	lacks(t, "the entry without sync", ulli.get(entryURL(entry, "")).Body.String(),
		`<a class="btn btn-secondary" href="`+path+`">Sync from repository</a>`)

	form := repoForm(games)
	form.Del("category")
	form.Set("token", "ghp_secretsecretsecret")
	rec := ulli.post(path, form)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("start: status %d to %q\n%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	body = ulli.get(path).Body.String()
	lacks(t, "the page after starting", body, "Sync settings saved. The repository is checked now.",
		`<span class="badge">Waiting</span>`, `<dt>Last check</dt><dd>Not yet</dd>`, `<dt>Last new version</dt><dd>None yet</dd>`,
		`value="lumen/factorio-bus"`, "Remove the stored access token",
		`<button class="btn btn-secondary" type="submit">Check now</button>`,
		`<button class="btn btn-ghost-danger" type="submit">Stop syncing</button>`,
		`<button class="btn btn-primary" type="submit">Save sync settings</button>`)
	shows(t, "the page after starting", body, "ghp_secretsecretsecret")

	// A check that finds a release.
	host.publish("101", "v1.4.2", "Fixes the balancer.", "bus.zip", "blueprint")
	runSync(t, srv, entry)
	body = ulli.get(path).Body.String()
	lacks(t, "the page after a check", body, `<span class="badge badge-success">Up to date</span>`)
	shows(t, "the page after a check", body, "Not yet", "None yet", "The last check did not work")

	// A check that fails says why, here and on the entry.
	srv.sync.UseHosts(func(reposync.Source, string) (repohost.Host, error) { return missingRepo{host}, nil })
	if result := runSync(t, srv, entry); result.Status != reposync.Failed {
		t.Fatalf("check of a vanished repository: %+v", result)
	}
	body = ulli.get(path).Body.String()
	lacks(t, "the page after a failed check", body, `<span class="badge badge-danger">Failed</span>`,
		"The last check did not work", "The repository was not found on GitHub.")
	lacks(t, "the entry after a failed check", ulli.get(entryURL(entry, "")).Body.String(),
		`<span class="sync-problem-title">The last check did not work.</span> The repository was not found on GitHub.`)

	// Saving bad settings keeps what is stored.
	bad := repoForm(games)
	bad.Set("repo", "")
	rec = ulli.post(path, bad)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad settings: status %d, want 422", rec.Code)
	}
	lacks(t, "the rejected settings", rec.Body.String(), "The settings were not saved", "Name the repository, for example owner/name.")
	if state, _, _ := srv.sync.Of(context.Background(), entry); state.Repo != "lumen/factorio-bus" {
		t.Errorf("stored repository is %q after a rejected form", state.Repo)
	}
}

// missingRepo is a host whose release question fails as for a repository
// that vanished.
type missingRepo struct{ *fakeRepoHost }

func (missingRepo) LatestRelease(context.Context, string, string) (repohost.Release, string, error) {
	return repohost.Release{}, "", repohost.ErrNotFound
}

// The sync of an entry belongs to its owner and to staff; nobody else
// reads its settings or changes them.
func TestSyncSettingsNeedRights(t *testing.T) {
	srv, _, games := syncSetup(t)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, true)
	follow(t, srv, "ulli", entry)
	path := entryURL(entry, "sync")
	form := repoForm(games)
	form.Set("repo", "olga/takeover")

	for _, name := range []string{"vera", "olga"} {
		c := signedIn(t, srv, name)
		if rec := c.get(path); rec.Code != http.StatusForbidden {
			t.Errorf("%s GET = %d, want 403", name, rec.Code)
		}
		for _, action := range []string{"", "/check", "/stop"} {
			if rec := c.post(path+action, form); rec.Code != http.StatusForbidden {
				t.Errorf("%s POST %s = %d, want 403", name, path+action, rec.Code)
			}
		}
		page := c.get(entryURL(entry, "")).Body.String()
		lacks(t, name+"'s entry page", page, "Synced from GitHub · lumen/factorio-bus")
		shows(t, name+"'s entry page", page, "Sync settings", `href="`+path+`"`)
	}
	visitor := newClient(t, srv.Handler())
	if rec := visitor.get(path); rec.Code != http.StatusSeeOther {
		t.Errorf("visitor GET = %d, want 303", rec.Code)
	}
	for _, action := range []string{"", "/check", "/stop"} {
		if rec := visitor.post(path+action, form); rec.Code != http.StatusUnauthorized {
			t.Errorf("visitor POST %s = %d, want 401", path+action, rec.Code)
		}
		if rec := signedIn(t, srv, "ulli").postRaw(path+action, form); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s without CSRF token = %d, want 403", path+action, rec.Code)
		}
	}
	if state, ok, _ := srv.sync.Of(context.Background(), entry); !ok || state.Repo != "lumen/factorio-bus" {
		t.Errorf("the sync changed: %+v (configured: %v)", state, ok)
	}

	// Staff may.
	for _, name := range []string{"mona", adminName} {
		c := signedIn(t, srv, name)
		if rec := c.get(path); rec.Code != http.StatusOK {
			t.Errorf("%s GET = %d, want 200", name, rec.Code)
		}
		lacks(t, name+"'s entry page", c.get(entryURL(entry, "")).Body.String(), `href="`+path+`">Sync settings</a>`)
	}
	// An entry that does not exist.
	if rec := signedIn(t, srv, "mona").get("/e/999/sync"); rec.Code != http.StatusNotFound {
		t.Errorf("sync page of a missing entry = %d, want 404", rec.Code)
	}
}

// Who may not set up the sync does not learn which private repository an
// entry follows.
func TestPrivateRepositoryStaysUnnamed(t *testing.T) {
	srv, _, games := syncSetup(t)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, true)
	_, err := srv.sync.Configure(context.Background(), subjectOf(t, srv, "ulli"), entry, reposync.Config{
		SourceID: 1, Repo: "lumen/secret-plans", Mode: reposync.Releases, Interval: reposync.DefaultInterval, Token: "ghp_secretsecretsecret",
	})
	if err != nil {
		t.Fatal(err)
	}
	page := signedIn(t, srv, "vera").get(entryURL(entry, "")).Body.String()
	lacks(t, "the viewer's page", page, "Synced from GitHub · private repository")
	shows(t, "the viewer's page", page, "secret-plans", "ghp_secretsecretsecret")
	page = signedIn(t, srv, "ulli").get(entryURL(entry, "")).Body.String()
	lacks(t, "the owner's page", page, "Synced from GitHub · lumen/secret-plans")
	shows(t, "the owner's page", page, "ghp_secretsecretsecret")
}

func TestCheckNowAndStopSyncing(t *testing.T) {
	srv, host, games := syncSetup(t)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, true)
	follow(t, srv, "ulli", entry)
	host.publish("101", "v1.4.2", "Fixes the balancer.", "bus.zip", "blueprint")
	runSync(t, srv, entry)
	ulli := signedIn(t, srv, "ulli")
	path := entryURL(entry, "sync")

	// After a check the next one is a day away; "Check now" makes it due.
	if due, err := srv.sync.RunDue(context.Background(), srv.log); err != nil || due != 0 {
		t.Fatalf("checks due right after a check: %d, %v", due, err)
	}
	host.publish("102", "v1.5.0", "More belts.", "bus.zip", "bigger blueprint")
	rec := ulli.post(path+"/check", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("check now: status %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	lacks(t, "the page after asking for a check", ulli.get(path).Body.String(), "Check requested. Reload in a moment to see the result.")
	if due, err := srv.sync.RunDue(context.Background(), srv.log); err != nil || due != 1 {
		t.Fatalf("checks run after \"Check now\": %d, %v", due, err)
	}
	lacks(t, "the entry after the check", ulli.get(entryURL(entry, "")).Body.String(), "v1.5.0")

	// Stopping ends the sync and keeps the versions.
	rec = ulli.post(path+"/stop", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(entry, "") {
		t.Fatalf("stop: status %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	page := ulli.get(entryURL(entry, "")).Body.String()
	lacks(t, "the entry after stopping", page, "Sync stopped. The versions of the entry stay.", "v1.5.0", "bus.zip",
		`href="`+path+`">Sync from repository</a>`)
	shows(t, "the entry after stopping", page, "Synced from GitHub")
	if _, ok, _ := srv.sync.Of(context.Background(), entry); ok {
		t.Error("the entry is still synced")
	}
	var versions int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM entry_versions WHERE entry_id = ?`, entry).Scan(&versions); err != nil || versions != 2 {
		t.Errorf("%d versions after stopping (%v), want 2", versions, err)
	}
	// There is nothing left to check; stopping twice does no harm.
	if rec := ulli.post(path+"/check", nil); rec.Code != http.StatusNotFound {
		t.Errorf("check on an entry without sync = %d, want 404", rec.Code)
	}
	if rec := ulli.post(path+"/stop", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("stop on an entry without sync = %d, want 303", rec.Code)
	}
}

// While an admin has paused sync, the pages say so instead of promising
// checks.
func TestPausedSyncIsShown(t *testing.T) {
	srv, _, games := syncSetup(t)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, true)
	follow(t, srv, "ulli", entry)
	if rec := adminClient(t, srv).post("/settings/sync/switch", url.Values{"enabled": {"0"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("pause: status %d", rec.Code)
	}
	ulli := signedIn(t, srv, "ulli")
	path := entryURL(entry, "sync")
	body := ulli.get(path).Body.String()
	lacks(t, "the paused sync page", body, "Sync is paused on this server", `<span class="badge badge-warning">Paused</span>`,
		`<dt>Next check</dt><dd>When sync is resumed</dd>`)
	shows(t, "the paused sync page", body, "Check now")
	lacks(t, "the paused entry page", ulli.get(entryURL(entry, "")).Body.String(), "Synced from GitHub · lumen/factorio-bus · paused")
	lacks(t, "the paused repository tab", ulli.get("/entries/new/repository").Body.String(),
		"Sync is paused on this server", "The files are fetched once an admin resumes sync.")
	// A check that failed before the pause is still told as a failure.
	sqlExec(t, srv, `UPDATE entry_sync SET status = 'failed', message = 'GitHub could not be reached.' WHERE entry_id = ?`, entry)
	lacks(t, "the paused page of a failed sync", ulli.get(path).Body.String(),
		`<span class="badge badge-warning">Paused</span>`, "The last check did not work", "GitHub could not be reached.")
	// The button is gone, the route still answers honestly.
	rec := ulli.post(path+"/check", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("check while paused: status %d", rec.Code)
	}
	lacks(t, "the page after asking while paused", ulli.get(path).Body.String(), "Sync is paused on this server. The check runs once it is resumed.")
	lacks(t, "the library while paused", ulli.get("/library").Body.String(),
		`<a class="sync-state sync-state-paused" href="`+path+`" aria-label="Paused: sync settings of Factorio bus">Paused</a>`)
}

// The Library says for every entry how its sync is doing.
func TestLibraryShowsSyncState(t *testing.T) {
	srv, host, games := syncSetup(t)
	plain := addEntry(t, srv, "ulli", games, "Iron farm", store.EntryPublic, true)
	waiting := addEntry(t, srv, "ulli", games, "Waiting bus", store.EntryPublic, true)
	fresh := addEntry(t, srv, "ulli", games, "Fresh bus", store.EntryPublic, true)
	broken := addEntry(t, srv, "ulli", games, "Broken bus", store.EntryPublic, true)
	for _, id := range []int64{waiting, fresh, broken} {
		follow(t, srv, "ulli", id)
	}
	host.publish("101", "v1.4.2", "Fixes the balancer.", "bus.zip", "blueprint")
	runSync(t, srv, fresh)
	srv.sync.UseHosts(func(reposync.Source, string) (repohost.Host, error) { return missingRepo{host}, nil })
	runSync(t, srv, broken)

	body := signedIn(t, srv, "ulli").get("/library").Body.String()
	link := func(id int64, state, label, title string) string {
		return `<a class="sync-state sync-state-` + state + `" href="` + entryURL(id, "sync") + `" aria-label="` + label + `: sync settings of ` + title + `">` + label + `</a>`
	}
	lacks(t, "the library", body, `<th scope="col">Sync</th>`,
		link(waiting, "pending", "Waiting", "Waiting bus"),
		link(fresh, "ok", "Up to date", "Fresh bus"),
		link(broken, "failed", "Failed", "Broken bus"))
	if n := strings.Count(body, `<span class="sync-off">Off</span>`); n != 1 {
		t.Errorf("%d rows say that sync is off, want 1", n)
	}
	shows(t, "the library", body, `href="`+entryURL(plain, "sync")+`"`)
}

// Setting up syncs makes this server ask other servers; a member cannot
// make it do that without end.
func TestSyncWritesAreRateLimited(t *testing.T) {
	srv, host, games := syncSetup(t)
	entry := addEntry(t, srv, "ulli", games, "Factorio bus", store.EntryPublic, true)
	follow(t, srv, "ulli", entry)
	ulli := signedIn(t, srv, "ulli")
	host.mu.Lock()
	before := host.asked
	host.mu.Unlock()
	form := repoForm(games)
	form.Set("repo", "")
	for i := 0; i < 10; i++ {
		if rec := ulli.post("/entries/new/repository", form); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("request %d: status %d, want 422", i+1, rec.Code)
		}
	}
	for _, target := range []string{"/entries/new/repository", entryURL(entry, "sync"), entryURL(entry, "sync/check")} {
		rec := ulli.post(target, repoForm(games))
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Errorf("POST %s after ten sync requests = %d (Retry-After %q), want 429", target, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	// Another member is not held back by it, and stopping always works.
	if rec := signedIn(t, srv, "olga").post("/entries/new/repository", repoForm(games)); rec.Code != http.StatusSeeOther {
		t.Errorf("another member = %d, want 303", rec.Code)
	}
	if rec := ulli.post(entryURL(entry, "sync/stop"), nil); rec.Code != http.StatusSeeOther {
		t.Errorf("stop while limited = %d, want 303", rec.Code)
	}
	host.mu.Lock()
	asked := host.asked - before
	host.mu.Unlock()
	if asked != 1 {
		t.Errorf("the host was asked %d times, want once (for the other member)", asked)
	}
}
