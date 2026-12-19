package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// settingsBody is the part of a settings page right of the section list.
func settingsBody(t *testing.T, page string) string {
	t.Helper()
	start := strings.Index(page, `<div class="settings-body">`)
	end := strings.Index(page, "</main>")
	if start < 0 || end < start {
		t.Fatal("page has no settings body")
	}
	return page[start:end]
}

var detail = regexp.MustCompile(`<dt>([^<]+)</dt><dd[^>]*>([^<]*)</dd>`)

// settingsDetails reads the values a settings page lists: "Access mode=Private".
func settingsDetails(body string) string {
	var out []string
	for _, m := range detail.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1]+"="+m[2])
	}
	return strings.Join(out, "|")
}

func TestGeneralSettingsAreForAdmins(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	rec := newClient(t, srv.Handler()).get("/settings")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next=%2Fsettings" {
		t.Errorf("visitor: status %d to %q, want the sign-in page", rec.Code, rec.Header().Get("Location"))
	}
	for _, name := range []string{"vera", "ulli", "mona"} {
		rec := signedIn(t, srv, name).get("/settings")
		if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "Access mode") {
			t.Errorf("%s: status %d, want a 403 without the settings", name, rec.Code)
		}
	}
	if rec := adminClient(t, srv).get("/settings"); rec.Code != http.StatusOK {
		t.Errorf("admin: status %d, want 200", rec.Code)
	}
}

func TestGeneralSettingsShowTheSetup(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*config.Config)
		details string
		texts   []string
	}{
		{
			name:    "as installed",
			mutate:  func(*config.Config) {},
			details: "Access mode=Private|New accounts=Invite link and admin approval|Waiting for approval=Nobody is waiting|Size limit per file=5 GB|Allowed file types=Every type",
			texts: []string{
				"Only signed-in members can see entries.",
				"People join with an invite link and wait for your approval.",
			},
		},
		{
			name: "public and closed",
			mutate: func(c *config.Config) {
				c.AccessMode, c.Registration, c.UploadMaxBytes = config.AccessPublic, config.RegistrationClosed, 200<<20
			},
			details: "Access mode=Public|New accounts=Closed|Waiting for approval=Nobody is waiting|Size limit per file=200 MB|Allowed file types=Every type",
			texts: []string{
				"Anyone can browse and download public entries.",
				"Registration is closed.",
			},
		},
		{
			name:    "invite only",
			mutate:  func(c *config.Config) { c.Registration = config.RegistrationInvite },
			details: "Access mode=Private|New accounts=Invite link|Waiting for approval=Nobody is waiting|Size limit per file=5 GB|Allowed file types=Every type",
			texts:   []string{"People join with an invite link and can sign in right away."},
		},
		{
			name:    "approval only",
			mutate:  func(c *config.Config) { c.Registration = config.RegistrationApproval },
			details: "Access mode=Private|New accounts=Admin approval|Waiting for approval=Nobody is waiting|Size limit per file=5 GB|Allowed file types=Every type",
			texts:   []string{"Anyone can register. New accounts wait for your approval"},
		},
	}
	for _, c := range cases {
		srv := newTestServer(t, c.mutate)
		body := settingsBody(t, adminClient(t, srv).get("/settings").Body.String())
		if got := settingsDetails(body); got != c.details {
			t.Errorf("%s: details = %q, want %q", c.name, got, c.details)
		}
		for _, want := range append(c.texts,
			"<code>access_mode</code>", "<code>registration</code>", "<code>upload_max_bytes</code>",
			`<a class="btn btn-secondary" href="/settings/users">Manage users and invites</a>`,
			`<a class="btn btn-secondary" href="/settings/storage">Change file types and quotas</a>`,
		) {
			if !strings.Contains(body, want) {
				t.Errorf("%s: page lacks %q", c.name, want)
			}
		}
		// Nothing here is a form field: the values come from the config file.
		if strings.Contains(body, "<input class") || strings.Contains(body, "<select") {
			t.Errorf("%s: page offers to edit what the config file sets", c.name)
		}
	}
}

func TestGeneralSettingsFollowWhatChanges(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	addUser(t, srv, "alan", store.RoleViewer, store.UserPending)
	body := settingsBody(t, admin.get("/settings").Body.String())
	if !strings.Contains(settingsDetails(body), "Waiting for approval=1 account is waiting") ||
		!strings.Contains(body, `<a class="btn btn-primary" href="/settings/users">Review accounts</a>`) {
		t.Error("one pending account: page does not lead to the review")
	}
	addUser(t, srv, "barbara", store.RoleViewer, store.UserPending)
	if rec := admin.post("/settings/storage/types", url.Values{"upload_types": {"zip, png"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save file types: status %d", rec.Code)
	}
	details := settingsDetails(settingsBody(t, admin.get("/settings").Body.String()))
	for _, want := range []string{"Waiting for approval=2 accounts are waiting", "Allowed file types=zip, png"} {
		if !strings.Contains(details, want) {
			t.Errorf("details = %q, want %q in them", details, want)
		}
	}
}

func TestGeneralSettingsOfferTheTheme(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	pressed := regexp.MustCompile(`<button class="segment" type="submit" name="theme" value="(\w+)" aria-pressed="true">`)
	themeOf := func() string {
		body := settingsBody(t, admin.get("/settings").Body.String())
		if !strings.Contains(body, `<form class="theme-switch settings-theme" method="post" action="/theme">`) ||
			strings.Count(body, `name="theme"`) != 3 || !strings.Contains(body, `name="csrf_token"`) {
			t.Fatal("settings have no theme switch with three choices and a token")
		}
		marked := pressed.FindAllStringSubmatch(body, -1)
		if len(marked) != 1 {
			t.Fatalf("%d themes marked, want one", len(marked))
		}
		return marked[0][1]
	}
	if got := themeOf(); got != "system" {
		t.Errorf("theme = %q, want system", got)
	}
	rec := admin.post("/theme", url.Values{"theme": {"dark"}}, "Referer", "http://example.com/settings")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("change theme: status %d", rec.Code)
	}
	if got := themeOf(); got != "dark" {
		t.Errorf("theme after the change = %q, want dark", got)
	}
}

// The section list names every settings page and marks the open one.
func TestSettingsSections(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	item := regexp.MustCompile(`<a class="sidenav-item" href="([^"]+)"( aria-current="page")?>([^<]+)</a>`)
	for path, label := range map[string]string{
		"/settings":            "General",
		"/settings/users":      "Users &amp; roles",
		"/settings/categories": "Categories &amp; fields",
		"/settings/storage":    "Storage",
		"/settings/sync":       "Sync sources",
		"/settings/backups":    "Backups",
		"/settings/export":     "Export",
	} {
		var all, marked []string
		for _, m := range item.FindAllStringSubmatch(admin.get(path).Body.String(), -1) {
			all = append(all, m[1])
			if m[2] != "" {
				marked = append(marked, m[3])
			}
		}
		if got := strings.Join(all, " "); got != "/settings /settings/users /settings/categories /settings/storage /settings/sync /settings/backups /settings/export" {
			t.Errorf("%s: sections = %q", path, got)
		}
		if len(marked) != 1 || marked[0] != label {
			t.Errorf("%s: marked %q, want %q", path, marked, label)
		}
	}
}
