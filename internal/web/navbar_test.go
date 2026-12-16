package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/web/templates"
)

// navbarOf cuts the navigation bar out of a page.
func navbarOf(t *testing.T, body string) string {
	t.Helper()
	start, end := strings.Index(body, `<nav class="navbar"`), strings.Index(body, "</header>")
	if start < 0 || end < start {
		t.Fatal("page has no navbar")
	}
	return body[start:end]
}

func TestAccountMenuShowsWhoIsSignedInAndWhatTheyMayOpen(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	cases := []struct {
		name, role        string
		uploads, settings bool
	}{
		{"vera", "Viewer", false, false},
		{"ulli", "Uploader", true, false},
		{adminName, "Admin", true, true},
	}
	for _, c := range cases {
		nav := navbarOf(t, signedIn(t, srv, c.name).get("/").Body.String())
		for _, want := range []string{
			`<details class="account"`,
			`<span class="visually-hidden">Account menu</span>`,
			`<span class="menu-name">` + c.name + `</span>`,
			`<span class="menu-role">` + c.role + `</span>`,
			`<span aria-hidden="true">` + strings.ToUpper(c.name[:1]) + `</span>`,
			`action="/theme"`,
			`action="/logout"`,
			`<button class="menu-item menu-item-danger" type="submit">Sign out</button>`,
		} {
			if !strings.Contains(nav, want) {
				t.Errorf("%s: navbar lacks %q", c.name, want)
			}
		}
		if got := strings.Contains(nav, `<a class="menu-item" href="/library">My uploads</a>`); got != c.uploads {
			t.Errorf("%s: menu offers My uploads = %v, want %v", c.name, got, c.uploads)
		}
		if got := strings.Contains(nav, `<a class="menu-item" href="/settings/users">Settings</a>`); got != c.settings {
			t.Errorf("%s: menu offers Settings = %v, want %v", c.name, got, c.settings)
		}
		if got := strings.Contains(nav, `>Upload</span>`); got != c.uploads {
			t.Errorf("%s: navbar offers Upload = %v, want %v", c.name, got, c.uploads)
		}
		// Every form in the navbar carries the token.
		if forms, tokens := strings.Count(nav, "<form"), strings.Count(nav, `name="csrf_token"`); forms != 2 || tokens != forms {
			t.Errorf("%s: %d forms with %d tokens, want 2 and 2", c.name, forms, tokens)
		}
	}
}

// The links fold into a menu on narrow screens only when there is more
// than one of them; the menu is plain HTML. Every member has more than
// one since Favorites and Collections exist; a visitor has none (see
// TestVisitorsGetNoAccountMenu).
func TestNavbarFoldsItsLinksIntoAMenu(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	for name, folds := range map[string]bool{"vera": true, "ulli": true, adminName: true} {
		nav := navbarOf(t, signedIn(t, srv, name).get("/").Body.String())
		toggle := strings.Contains(nav, `<details class="nav-toggle"`) && strings.Contains(nav, `<span class="visually-hidden">Menu</span>`)
		if toggle != folds || strings.Contains(nav, `nav-items-fold`) != folds {
			t.Errorf("%s: navbar folds = %v, want %v", name, toggle, folds)
		}
		// One list of links serves both layouts: no address appears twice.
		links := regexp.MustCompile(`<a class="nav-item[^"]*" href="([^"]+)"`).FindAllStringSubmatch(nav, -1)
		seen := map[string]bool{}
		for _, link := range links {
			if seen[link[1]] {
				t.Errorf("%s: navbar links to %s twice", name, link[1])
			}
			seen[link[1]] = true
		}
		if !seen["/"] || (len(links) > 1) != folds {
			t.Errorf("%s: navbar links = %v", name, links)
		}
		if strings.Contains(nav, "<script") || inlineEvent.MatchString(nav) || inlineStyle.MatchString(nav) {
			t.Errorf("%s: navbar relies on script or inline style", name)
		}
	}
}

func TestVisitorsGetNoAccountMenu(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	body := newClient(t, srv.Handler()).get("/").Body.String()
	nav := navbarOf(t, body)
	for _, hidden := range []string{`class="account"`, `action="/theme"`, `action="/logout"`, `nav-toggle`, `class="nav-item`, "Upload"} {
		if strings.Contains(nav, hidden) {
			t.Errorf("visitor's navbar shows %q", hidden)
		}
	}
	for _, want := range []string{`href="/search"`, `href="/login">Sign in</a>`, `<a class="wordmark" href="/">FlowShelf</a>`} {
		if !strings.Contains(nav, want) {
			t.Errorf("visitor's navbar lacks %q", want)
		}
	}
}

func TestThemeSwitch(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	pressed := func(body, value string) bool {
		return strings.Contains(body, `value="`+value+`" aria-pressed="true"`)
	}

	body := admin.get("/").Body.String()
	if !pressed(body, "system") || strings.Count(body, `aria-pressed="true"`) != 1 {
		t.Error("a new visitor's theme is not System")
	}

	// Choosing a theme returns to the page the form was on.
	rec := admin.post("/theme", url.Values{"theme": {"dark"}}, "Referer", "http://example.com/settings/users?page=2")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/users?page=2" {
		t.Fatalf("choose dark: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	cookie := admin.cookies[themeCookie]
	if cookie == nil || cookie.Value != "dark" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge < 30*24*60*60 {
		t.Fatalf("theme cookie = %+v", cookie)
	}
	body = admin.get("/").Body.String()
	if !strings.Contains(body, `data-theme-pref="dark" data-theme="dark"`) || !pressed(body, "dark") {
		t.Error("the page after choosing Dark is not dark")
	}

	if rec := admin.post("/theme", url.Values{"theme": {"light"}}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("choose light without Referer: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if body := admin.get("/").Body.String(); !strings.Contains(body, `data-theme-pref="light" data-theme="light"`) || !pressed(body, "light") {
		t.Error("the page after choosing Light is not light")
	}

	// System forgets the choice again.
	if rec := admin.post("/theme", url.Values{"theme": {"system"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("choose system: status %d", rec.Code)
	}
	if _, kept := admin.cookies[themeCookie]; kept {
		t.Error("choosing System keeps the theme cookie")
	}
	if body := admin.get("/").Body.String(); !strings.Contains(body, `data-theme-pref="system"`) || !pressed(body, "system") {
		t.Error("the page after choosing System does not follow the system")
	}
}

func TestThemeSwitchRefusesWhatItDoesNotKnow(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	for _, theme := range []string{"", "blue", "dark; Path=/x", "DARK"} {
		if rec := admin.post("/theme", url.Values{"theme": {theme}}); rec.Code != http.StatusBadRequest {
			t.Errorf("theme %q: status %d, want 400", theme, rec.Code)
		}
	}
	if _, set := admin.cookies[themeCookie]; set {
		t.Error("an unknown theme left a cookie behind")
	}
	// Without the token nothing changes.
	if rec := admin.postRaw("/theme", url.Values{"theme": {"dark"}}); rec.Code != http.StatusForbidden {
		t.Errorf("no CSRF token: status %d, want 403", rec.Code)
	}
	if _, set := admin.cookies[themeCookie]; set {
		t.Error("a request without token changed the theme")
	}
	// Visitors have no switch, and the address is not for them either.
	visitor := newClient(t, newTestServer(t, publicAccess).Handler())
	if rec := visitor.post("/theme", url.Values{"theme": {"dark"}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("visitor: status %d, want 401", rec.Code)
	}
	if _, set := visitor.cookies[themeCookie]; set {
		t.Error("a visitor's request set a theme")
	}
}

// The way back is always a path on this site, whatever the Referer says.
func TestThemeSwitchNeverLeavesTheSite(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	cases := map[string]string{
		"http://example.com/e/7":                   "/e/7",
		"http://example.com/search?q=a%20b&page=2": "/search?q=a%20b&page=2",
		"http://example.com/c/games#files":         "/c/games",
		"https://evil.example/steal":               "/",
		"http://example.com//evil.example/steal":   "/",
		"//evil.example/steal":                     "/",
		"http://example.com":                       "/",
		"javascript:alert(1)":                      "/",
		"http://example.com/\\evil.example":        "/%5Cevil.example",
		"::not a url::":                            "/",
	}
	for referer, want := range cases {
		rec := admin.post("/theme", url.Values{"theme": {templates.ThemeDark}}, "Referer", referer)
		if got := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || got != want {
			t.Errorf("Referer %q: status %d, Location %q, want %q", referer, rec.Code, got, want)
		}
	}
}
