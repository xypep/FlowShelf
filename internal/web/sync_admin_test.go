package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

func TestSyncSettingsPage(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	body := admin.get("/settings/sync").Body.String()
	for _, want := range []string{
		`<h1>Sync sources</h1>`,
		`<span class="badge badge-success">On</span>`,
		`<button class="btn btn-secondary" type="submit">Pause sync</button>`,
		`<td data-label="Name">GitHub</td>`,
		`<td data-label="Address" class="cell-wrap">https://github.com</td>`,
		`aria-label="Remove source GitHub"`,
		`<summary class="btn btn-secondary">Add source</summary>`,
		`<option value="gitea" selected>Forgejo / Gitea</option>`,
		`<option value="gitlab">GitLab</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(body, "Last check failed") {
		t.Error("the page counts failed checks although nothing is synced")
	}
}

func TestAdminPausesAndResumesSync(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	rec := admin.post("/settings/sync/switch", url.Values{"enabled": {"0"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/sync" {
		t.Fatalf("pause: status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	body := admin.get("/settings/sync").Body.String()
	for _, want := range []string{
		"Sync paused. No repository is contacted.",
		`<span class="badge badge-warning">Paused</span>`,
		`<button class="btn btn-primary" type="submit">Resume sync</button>`,
		"Paused: no repository is contacted.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("paused page lacks %s", want)
		}
	}
	if on, err := srv.sync.Enabled(t.Context()); err != nil || on {
		t.Errorf("enabled: %v, %v", on, err)
	}
	if rec := admin.post("/settings/sync/switch", url.Values{"enabled": {"1"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("resume: status %d", rec.Code)
	}
	if body := admin.get("/settings/sync").Body.String(); !strings.Contains(body, "Sync resumed.") || !strings.Contains(body, "Pause sync") {
		t.Error("the page does not show that sync is on again")
	}
	if rec := admin.post("/settings/sync/switch", url.Values{"enabled": {"maybe"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("nonsense value: status %d, want 400", rec.Code)
	}
}

// The config file decides until the switch is used.
func TestSyncStartsAsTheConfigSays(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.SyncEnabled = false })
	body := adminClient(t, srv).get("/settings/sync").Body.String()
	if !strings.Contains(body, `<span class="badge badge-warning">Paused</span>`) {
		t.Error("sync is shown as on although the config file switches it off")
	}
}

func TestAdminManagesSyncSources(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	rec := admin.post("/settings/sync/sources", url.Values{"kind": {"gitea"}, "name": {" Codeberg "}, "address": {"https://codeberg.org/"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/sync" {
		t.Fatalf("add: status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	body := admin.get("/settings/sync").Body.String()
	for _, want := range []string{
		"Source added.", `<td data-label="Name">Codeberg</td>`, `<td data-label="Type">Forgejo / Gitea</td>`,
		`<td data-label="Address" class="cell-wrap">https://codeberg.org</td>`, `action="/settings/sync/sources/2/delete"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}

	// A rejected form comes back with what was typed and says what is wrong.
	rec = admin.post("/settings/sync/sources", url.Values{"kind": {"gitlab"}, "name": {"codeberg"}, "address": {"not an address"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rejected form: status %d, want 422", rec.Code)
	}
	body = rec.Body.String()
	for _, want := range []string{
		`<details class="disclosure" open>`, `<option value="gitlab" selected>GitLab</option>`, `value="codeberg"`, `value="not an address"`,
		"Enter the address of the service, for example https://codeberg.org.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the rejected form lacks %s", want)
		}
	}
	rec = admin.post("/settings/sync/sources", url.Values{"kind": {"gitlab"}, "name": {"<b>codeberg</b>"}, "address": {"https://codeberg.org"}})
	if body := rec.Body.String(); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "This service is already in the list.") || strings.Contains(body, "<b>codeberg") {
		t.Errorf("duplicate address: status %d", rec.Code)
	}

	// A source entries sync from stays; the page offers no button for it.
	entry := addEntry(t, srv, adminName, addCategory(t, srv, 0, "Tools", store.CategoryInherit), "Synced", store.EntryPublic, false)
	sqlExec(t, srv, `INSERT INTO entry_sync (entry_id, host_id, repo, mode, interval_s, status, next_at, created_at, updated_at)
		VALUES (?, 2, 'a/b', 'releases', 3600, 'failed', 1, 1, 1)`, entry)
	body = admin.get("/settings/sync").Body.String()
	if strings.Contains(body, `action="/settings/sync/sources/2/delete"`) {
		t.Error("the page offers to remove a source that is in use")
	}
	for _, want := range []string{`<dd class="num">1 entry</dd>`, "Last check failed", `<td data-label="Entries" class="num">1</td>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	rec = admin.post("/settings/sync/sources/2/delete", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("remove in use: status %d", rec.Code)
	}
	if body := admin.get("/settings/sync").Body.String(); !strings.Contains(body, "Entries still sync from this source.") || !strings.Contains(body, "Codeberg") {
		t.Error("a source in use was removed, or the page does not say why not")
	}

	sqlExec(t, srv, `DELETE FROM entry_sync`)
	if rec := admin.post("/settings/sync/sources/2/delete", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("remove: status %d", rec.Code)
	}
	if body := admin.get("/settings/sync").Body.String(); !strings.Contains(body, "Source removed.") || strings.Contains(body, "Codeberg</td>") {
		t.Error("the source is still listed after removing it")
	}
	if rec := admin.post("/settings/sync/sources/nope/delete", nil); rec.Code != http.StatusNotFound {
		t.Errorf("remove with a broken id: status %d, want 404", rec.Code)
	}
	// Without any source the page says what that means.
	admin.post("/settings/sync/sources/1/delete", nil)
	if body := admin.get("/settings/sync").Body.String(); !strings.Contains(body, "No sources. Until you add one, nobody can sync an entry from a repository.") {
		t.Error("the empty list is not explained")
	}
}

func TestSyncSettingsAreForAdmins(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	for _, name := range []string{"vera", "ulli", "mona"} {
		member := signedIn(t, srv, name)
		if rec := member.get("/settings/sync"); rec.Code != http.StatusForbidden {
			t.Errorf("%s opens the page: status %d, want 403", name, rec.Code)
		}
		for target, form := range map[string]url.Values{
			"/settings/sync/switch":           {"enabled": {"0"}},
			"/settings/sync/sources":          {"kind": {"gitea"}, "name": {"Mine"}, "address": {"https://evil.example"}},
			"/settings/sync/sources/1/delete": nil,
		} {
			if rec := member.post(target, form); rec.Code != http.StatusForbidden {
				t.Errorf("%s posts to %s: status %d, want 403", name, target, rec.Code)
			}
		}
	}
	if on, _ := srv.sync.Enabled(t.Context()); !on {
		t.Error("a member without admin rights switched sync off")
	}
	var sources int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM sync_hosts`).Scan(&sources); err != nil || sources != 1 {
		t.Errorf("%d sources (%v), want 1", sources, err)
	}
}
