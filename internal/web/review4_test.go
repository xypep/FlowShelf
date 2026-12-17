package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/collections"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/suggestions"
	"github.com/xypep/flowshelf/web/static"
	"github.com/xypep/flowshelf/web/templates"
)

// The roles a page is checked for, in the order of the columns of pageMatrix.
// "visitor" has no account; "olga" may upload but owns nothing; "ulli" owns
// the entry of the fixture.
var pageCast = []string{"visitor", "vera", "olga", "ulli", "mona", adminName}

// Shorthands for the rows of pageMatrix.
const (
	ok     = http.StatusOK
	login  = http.StatusSeeOther  // to the sign-in page, with the way back
	home   = -http.StatusSeeOther // to the home page: nothing to do here when signed in
	denied = http.StatusForbidden
	gone   = http.StatusNotFound
)

// pageRow says what one page answers on a private instance, role by role,
// and what a visitor without an account gets on a public one.
type pageRow struct {
	// route is the pattern as registered, path the address requested.
	route, path string
	// private holds the status for each of pageCast.
	private [6]int
	// public is the status for a visitor on a public instance.
	public int
	// heading is the <h1> of the page when it is shown.
	heading string
}

// pageMatrix lists every page of the server. Entry 1 is public and owned
// by ulli and has comment 1 by the admin; category 1 is "Games" with
// field 1; collection 1 is ulli's public "Farms" with the entry in it;
// suggestion 1 is vera's "Factorio" below Games.
var pageMatrix = []pageRow{
	{"/", "/", [6]int{login, ok, ok, ok, ok, ok}, ok, "FlowShelf"},
	{"/c/*", "/c/games", [6]int{login, ok, ok, ok, ok, ok}, ok, "Games"},
	{"/search", "/search?q=iron", [6]int{login, ok, ok, ok, ok, ok}, ok, "Search"},
	{"/e/{id}", "/e/1", [6]int{login, ok, ok, ok, ok, ok}, ok, "Iron Farm"},
	{"/u/{username}", "/u/ulli", [6]int{login, ok, ok, ok, ok, ok}, ok, "ulli"},
	// Signed-in members only.
	{"/library", "/library", [6]int{login, ok, ok, ok, ok, ok}, login, "Library"},
	{"/favorites", "/favorites", [6]int{login, ok, ok, ok, ok, ok}, login, "Favorites"},
	{"/collections", "/collections", [6]int{login, ok, ok, ok, ok, ok}, login, "Collections"},
	{"/collections/new", "/collections/new", [6]int{login, ok, ok, ok, ok, ok}, login, "New collection"},
	// A public collection is for everybody who may look around; changing it is for its owner alone.
	{"/collections/{id}", "/collections/1", [6]int{login, ok, ok, ok, ok, ok}, ok, "Farms"},
	{"/collections/{id}/edit", "/collections/1/edit", [6]int{login, denied, denied, ok, denied, denied}, login, "Edit collection"},
	// Uploading: whoever may create entries; changing: the owner and staff.
	{"/entries/new", "/entries/new", [6]int{login, denied, ok, ok, ok, ok}, login, "New entry"},
	{"/e/{id}/edit", "/e/1/edit", [6]int{login, denied, denied, ok, ok, ok}, login, "Edit entry"},
	{"/e/{id}/versions/new", "/e/1/versions/new", [6]int{login, denied, denied, ok, ok, ok}, login, "New version"},
	// Repository sync: making an entry from a repository like uploading; the
	// sync of an entry is set up by its owner and by staff.
	{"/entries/new/repository", "/entries/new/repository", [6]int{login, denied, ok, ok, ok, ok}, login, "New entry"},
	{"/entries/new/zip", "/entries/new/zip", [6]int{login, denied, ok, ok, ok, ok}, login, "New entry"},
	{"/entries/new/smart", "/entries/new/smart", [6]int{login, denied, ok, ok, ok, ok}, login, "New entry"},
	{"/e/{id}/sync", "/e/1/sync", [6]int{login, denied, denied, ok, ok, ok}, login, "Sync settings"},
	// A comment is rewritten by its author alone; the one of the fixture is the admin's.
	{"/e/{id}/comments/{comment}/edit", "/e/1/comments/1/edit", [6]int{login, denied, denied, denied, denied, ok}, login, "Edit comment"},
	// Reporting: every member, except about their own content.
	{"/e/{id}/report", "/e/1/report", [6]int{login, ok, ok, denied, ok, ok}, login, "Report entry"},
	{"/e/{id}/comments/{comment}/report", "/e/1/comments/1/report", [6]int{login, ok, ok, ok, ok, denied}, login, "Report comment"},
	// Category suggestions: every member reads, writes and discusses; suggestion 1 is vera's.
	{"/suggestions", "/suggestions", [6]int{login, ok, ok, ok, ok, ok}, login, "Category suggestions"},
	{"/suggestions/new", "/suggestions/new", [6]int{login, ok, ok, ok, ok, ok}, login, "Suggest category"},
	{"/suggestions/{id}", "/suggestions/1", [6]int{login, ok, ok, ok, ok, ok}, login, "Factorio"},
	// Moderation.
	{"/moderation", "/moderation", [6]int{login, denied, denied, denied, ok, ok}, login, "Moderation queue"},
	// Administration.
	{"/stats", "/stats", [6]int{login, denied, denied, denied, denied, ok}, login, "Stats"},
	{"/settings", "/settings", [6]int{login, denied, denied, denied, denied, ok}, login, "Settings"},
	{"/settings/users", "/settings/users", [6]int{login, denied, denied, denied, denied, ok}, login, "Users &amp; roles"},
	{"/settings/categories", "/settings/categories", [6]int{login, denied, denied, denied, denied, ok}, login, "Categories"},
	{"/settings/categories/{id}", "/settings/categories/1", [6]int{login, denied, denied, denied, denied, ok}, login, "Edit Games"},
	{"/settings/fields/{fieldID}", "/settings/fields/1", [6]int{login, denied, denied, denied, denied, ok}, login, "Edit field Platform"},
	{"/settings/storage", "/settings/storage", [6]int{login, denied, denied, denied, denied, ok}, login, "Storage"},
	{"/settings/sync", "/settings/sync", [6]int{login, denied, denied, denied, denied, ok}, login, "Sync sources"},
	{"/settings/backups", "/settings/backups", [6]int{login, denied, denied, denied, denied, ok}, login, "Backups"},
	{"/settings/export", "/settings/export", [6]int{login, denied, denied, denied, denied, ok}, login, "Export"},
	// Getting an account: for visitors; who has one is sent home.
	{"/login", "/login", [6]int{ok, home, home, home, home, home}, ok, "Sign in"},
	{"/register", "/register", [6]int{denied, home, home, home, home, home}, denied, "Invite link needed"},
	{"/invite/{token}", "/invite/INVITE", [6]int{ok, home, home, home, home, home}, ok, "Accept invite"},
	// First run only: gone once an admin exists.
	{"/setup", "/setup", [6]int{gone, gone, gone, gone, gone, gone}, gone, "Page not found"},
}

// Routes that answer GET without being a page: files, pictures, data for
// scripts, redirects. Each has its own tests.
var notPages = map[string]string{
	"/static/*":                        "style sheets and scripts",
	"/healthz":                         "health check",
	"/e/{id}/files/{file}/{name}":      "download",
	"/e/{id}/texts/{text}":             "text content as .txt (download, read by the copy button)",
	"/e/{id}/images/{image}/{file}":    "picture of an entry",
	"/media/youtube/{file}":            "cached YouTube picture",
	"/tags/suggest":                    "tag suggestions (fragment)",
	"/random":                          "redirect to a random entry",
	"/e/{id}/comments/{comment}":       "redirect to a comment on the page of its entry (the comment alone for HTMX)",
	"/e/{id}/export":                   "entry export as ZIP (transfer_test.go)",
	"/e/{id}/versions/{version}/zip":   "all files of a version as one ZIP (transfer_test.go)",
	"/settings/categories/{id}/export": "category export as ZIP (transfer_test.go)",
}

// reviewInstance sets up what pageMatrix expects and signs everybody in.
// The entry links to another site in every way an entry can, so the pages
// can be checked for requests they must not cause.
func reviewInstance(t *testing.T, public bool) (*Server, map[string]*client, string) {
	t.Helper()
	var srv *Server
	if public {
		srv = newTestServer(t, publicAccess)
	} else {
		srv = newTestServer(t)
	}
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addField(t, srv, games, "Platform", store.FieldText)
	switchTexts(t, srv, games, categories.TextsOn)
	_, err := srv.entries.Create(context.Background(), subjectOf(t, srv, "ulli"), entries.Input{
		Texts:      []entries.TextInput{{Format: entries.FormatBlueprint, Body: blueprintString(t, "book.txt")}},
		CategoryID: games, Title: "Iron Farm", Visibility: store.EntryPublic, Publish: true, Form: url.Values{},
		Description:    "Fast.\n\n![plan](https://pictures.example/plan.png)\n\n[Guide](https://guide.example/iron)\n\n<img src=\"https://pictures.example/raw.png\">",
		SourceURL:      "https://source.example/iron-farm",
		OriginalAuthor: "Ada",
		Videos:         "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		Tags:           "iron, farm",
	})
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	if _, err := srv.comments.Post(context.Background(), subjectOf(t, srv, adminName), 1, "Runs **fine**, see https://notes.example/run"); err != nil {
		t.Fatalf("create comment: %v", err)
	}
	if _, err := srv.suggestions.Create(context.Background(), subjectOf(t, srv, "vera"), suggestions.Input{ParentID: games, Name: "Factorio", Reason: "For blueprints."}); err != nil {
		t.Fatalf("create suggestion: %v", err)
	}
	farms, err := srv.collections.Create(context.Background(), subjectOf(t, srv, "ulli"), collections.Input{Name: "Farms", Description: "Everything that farms itself.", Public: true})
	if err != nil {
		t.Fatalf("create collection: %v", err)
	}
	if err := srv.collections.SetEntry(context.Background(), subjectOf(t, srv, "ulli"), farms, 1, true); err != nil {
		t.Fatalf("fill collection: %v", err)
	}
	clients := map[string]*client{"visitor": newClient(t, srv.Handler())}
	for _, name := range pageCast[1:] {
		clients[name] = signedIn(t, srv, name)
	}
	invite := createInvite(t, clients[adminName], store.RoleViewer)
	return srv, clients, invite
}

func (row pageRow) address(invite string) string {
	if row.route == "/invite/{token}" {
		return invite
	}
	return row.path
}

// asAdmin picks what the admin of a private instance gets.
func asAdmin(row pageRow) int { return row.private[len(pageCast)-1] }

var pageHeading = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)

// headingOf is the text of the page's <h1>.
func headingOf(body string) string {
	m := pageHeading.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(m[1], ""))
}

// DoD of phase 4: a handler test for every page. This fails as soon as a
// route is added that is neither in pageMatrix nor named in notPages.
func TestEveryPageIsInThePageMatrix(t *testing.T) {
	srv := newTestServer(t)
	listed := map[string]bool{}
	for _, row := range pageMatrix {
		listed[row.route] = true
	}
	registered := map[string]bool{}
	err := chi.Walk(srv.Handler().(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != http.MethodGet {
			return nil
		}
		registered[route] = true
		if !listed[route] && notPages[route] == "" {
			t.Errorf("GET %s is not covered: add it to pageMatrix (or to notPages if it is not a page)", route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for route := range listed {
		if !registered[route] {
			t.Errorf("pageMatrix lists %s, which is not a route", route)
		}
	}
	for route := range notPages {
		if !registered[route] {
			t.Errorf("notPages lists %s, which is not a route", route)
		}
	}
}

// Status, rights and the key content of every page, for every role.
func TestEveryPageByRole(t *testing.T) {
	_, clients, invite := reviewInstance(t, false)
	check := func(who string, c *client, row pageRow, invite string, want int) {
		t.Helper()
		target := row.address(invite)
		rec := c.get(target)
		body := rec.Body.String()
		switch want {
		case ok:
			if rec.Code != ok || headingOf(body) != row.heading {
				t.Errorf("%s as %s: status %d with heading %q, want 200 with %q", target, who, rec.Code, headingOf(body), row.heading)
			}
			if !strings.Contains(body, `<nav class="navbar"`) || !strings.Contains(body, `<main id="main"`) || !strings.Contains(body, "· FlowShelf</title>") && row.path != "/" {
				t.Errorf("%s as %s: not a full page in the site layout", target, who)
			}
		case login:
			wantLocation := "/login"
			if target != "/" {
				wantLocation += "?next=" + url.QueryEscape(target)
			}
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != wantLocation {
				t.Errorf("%s as %s: status %d to %q, want 303 to %q", target, who, rec.Code, rec.Header().Get("Location"), wantLocation)
			}
			if rec.Body.Len() > 200 {
				t.Errorf("%s as %s: the redirect carries a page", target, who)
			}
		case home:
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
				t.Errorf("%s as %s: status %d to %q, want 303 to /", target, who, rec.Code, rec.Header().Get("Location"))
			}
		case denied, gone:
			if rec.Code != want {
				t.Errorf("%s as %s: status %d, want %d", target, who, rec.Code, want)
			}
			// A refusal is a page of its own and shows nothing of the real one.
			if !strings.Contains(body, `<nav class="navbar"`) || rec.Code == denied && row.path != "/register" && headingOf(body) != "Access denied" {
				t.Errorf("%s as %s: refusal is not the error page (heading %q)", target, who, headingOf(body))
			}
			if row.path != "/register" && row.path != "/setup" && headingOf(body) == row.heading {
				t.Errorf("%s as %s: refusal shows the page", target, who)
			}
		}
		if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s as %s: answer lacks the security headers or may be cached", target, who)
		}
	}
	for _, row := range pageMatrix {
		for i, who := range pageCast {
			check(who, clients[who], row, invite, row.private[i])
		}
	}
	_, publicClients, publicInvite := reviewInstance(t, true)
	for _, row := range pageMatrix {
		check("visitor (public instance)", publicClients["visitor"], row, publicInvite, row.public)
		// Opening the instance changes nothing for members.
		if got := publicClients[adminName].get(row.address(publicInvite)).Code; row.private[5] > 0 && got != row.private[5] {
			t.Errorf("%s as admin on a public instance: status %d, want %d", row.path, got, row.private[5])
		}
	}
}

// pagesShown returns the body of every page that is shown to a client;
// shown picks the expectation that applies to it.
func pagesShown(t *testing.T, c *client, invite string, shown func(pageRow) int) map[string]string {
	t.Helper()
	pages := map[string]string{}
	for _, row := range pageMatrix {
		if shown(row) != ok {
			continue
		}
		rec := c.get(row.address(invite))
		if rec.Code != ok {
			t.Fatalf("%s: status %d", row.path, rec.Code)
		}
		pages[row.path] = rec.Body.String()
	}
	if len(pages) < 3 {
		t.Fatalf("only %d pages shown", len(pages))
	}
	return pages
}

// Attributes that make a browser fetch something (or send a form) when a
// page is shown or used. Links people follow themselves (<a href>) are
// checked separately.
var fetching = regexp.MustCompile(`(?s)<(link|script|img|source|iframe|embed|object|video|audio|form|input|button|use|image)\b[^>]*?\s(src|srcset|href|action|formaction|poster|data|xlink:href)="([^"]*)"`)

var htmxAddress = regexp.MustCompile(`\shx-(?:get|post|put|patch|delete)="([^"]*)"`)

var anchor = regexp.MustCompile(`(?s)<a\b([^>]*?)\shref="([^"]*)"([^>]*)>`)

// local reports whether an address stays on this site.
func local(address string) bool {
	return strings.HasPrefix(address, "/") && !strings.HasPrefix(address, "//") || strings.HasPrefix(address, "#") || address == ""
}

// DoD of phase 4: no request to another site when a page loads – no
// fonts, CDN, trackers, and no picture an entry points to.
func TestPagesLoadNothingFromOtherSites(t *testing.T) {
	_, clients, invite := reviewInstance(t, true)
	pages := pagesShown(t, clients[adminName], invite, asAdmin)
	for path, body := range pagesShown(t, clients["visitor"], invite, func(row pageRow) int { return row.public }) {
		pages["visitor "+path] = body
	}
	for path, body := range pages {
		for _, m := range fetching.FindAllStringSubmatch(body, -1) {
			for _, address := range strings.Split(m[3], ",") {
				address = strings.Fields(strings.TrimSpace(address) + " x")[0]
				if !local(address) {
					t.Errorf("%s: <%s %s> points to %q", path, m[1], m[2], address)
				}
			}
		}
		for _, m := range htmxAddress.FindAllStringSubmatch(body, -1) {
			if !local(m[1]) {
				t.Errorf("%s: HTMX request to %q", path, m[1])
			}
		}
		for _, banned := range []string{"<style", ` style="`, "@import", "<iframe", "<embed", "<object", "<video", "<audio", "fonts.googleapis", "<base "} {
			if strings.Contains(body, banned) {
				t.Errorf("%s: page contains %q", path, banned)
			}
		}
		// A link to another site is followed on purpose, and tells that site nothing.
		for _, m := range anchor.FindAllStringSubmatch(body, -1) {
			if local(m[2]) {
				continue
			}
			attrs := m[1] + m[3]
			if !strings.HasPrefix(m[2], "https://") && !strings.HasPrefix(m[2], "http://") {
				t.Errorf("%s: link with an address that is neither local nor http(s): %q", path, m[2])
			}
			if !strings.Contains(attrs, "noopener") || !strings.Contains(attrs, "noreferrer") {
				t.Errorf("%s: link to %q lacks rel noopener noreferrer", path, m[2])
			}
		}
	}
	// The entry of the fixture names other sites in every field that takes
	// one: the page links to them but loads nothing from them.
	entry := pages["/e/1"]
	for _, want := range []string{`href="https://source.example/iron-farm"`, `href="https://guide.example/iron"`, "youtube.com/watch?v=dQw4w9WgXcQ"} {
		if !strings.Contains(entry, want) {
			t.Errorf("entry page lacks %q", want)
		}
	}
	if strings.Contains(entry, `src="https://`) || strings.Contains(entry, "ytimg.com") || strings.Contains(entry, "youtube.com/embed") {
		t.Error("entry page embeds something from another site")
	}

	// Style sheets and our own scripts name no other site either.
	h := newTestServer(t).Handler()
	for _, name := range []string{"css/base.css", "css/components.css", "js/app.js", "js/upload.js", "js/smart.js"} {
		rec := get(t, h, static.URL(name))
		if rec.Code != ok {
			t.Fatalf("%s: status %d", name, rec.Code)
		}
		asset := rec.Body.String()
		for _, banned := range []string{"http://", "https://", "@import", "@font-face", "url(//"} {
			if strings.Contains(asset, banned) {
				t.Errorf("%s contains %q", name, banned)
			}
		}
	}
	// And the policy sent with every page would stop a request that slipped through.
	policy := get(t, h, "/login").Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(policy, "default-src 'none'") || strings.Contains(policy, "http") || strings.Contains(policy, "*") || strings.Contains(policy, "unsafe") {
		t.Errorf("content security policy = %q", policy)
	}
}

var (
	formTag     = regexp.MustCompile(`(?s)<form\b[^>]*>`)
	htmxElement = regexp.MustCompile(`(?s)<(\w+)\b([^>]*\shx-(?:get|post)="[^"]*"[^>]*)>`)
	plainButton = regexp.MustCompile(`(?s)<button\b[^>]*\stype="button"[^>]*>`)
	anyButton   = regexp.MustCompile(`(?s)<button\b[^>]*>`)
	handler     = regexp.MustCompile(`(?i)\son[a-z]+="`)
)

// DoD of phase 4: every page works without JavaScript (the dropzone and
// the smart import excepted). What a script improves must be built on
// something that works without it.
func TestPagesWorkWithoutJavaScript(t *testing.T) {
	_, clients, invite := reviewInstance(t, false)
	pages := pagesShown(t, clients[adminName], invite, asAdmin)
	pages["visitor /login"] = clients["visitor"].get("/login").Body.String()
	pages["visitor invite"] = clients["visitor"].get(invite).Body.String()
	forms, enhanced := 0, 0
	for path, body := range pages {
		// A form is sent by the browser itself: method and address are there.
		for _, form := range formTag.FindAllString(body, -1) {
			forms++
			if !strings.Contains(form, ` method="`) || !strings.Contains(form, ` action="`) {
				t.Errorf("%s: form cannot be sent without a script: %s", path, form)
			}
		}
		// What HTMX fetches is also a link, a form, or a named field of a form.
		for _, m := range htmxElement.FindAllStringSubmatch(body, -1) {
			enhanced++
			tag, attrs := m[1], m[2]
			switch {
			case tag == "a" && strings.Contains(attrs, ` href="`):
			case tag == "form" && strings.Contains(attrs, ` action="`):
			case (tag == "select" || tag == "input" || tag == "button" || tag == "textarea") && strings.Contains(attrs, ` name="`):
			default:
				t.Errorf("%s: <%s> only works with HTMX: %s", path, tag, attrs)
			}
		}
		// A button that does nothing without a script stays hidden until a script shows it.
		for _, button := range plainButton.FindAllString(body, -1) {
			if !strings.Contains(button, " hidden") {
				t.Errorf("%s: button without a function of its own is visible: %s", path, button)
			}
		}
		// Every other button belongs to a form and sends it.
		for _, button := range anyButton.FindAllString(body, -1) {
			if !strings.Contains(button, ` type="submit"`) && !strings.Contains(button, ` type="button"`) {
				t.Errorf("%s: button without a type: %s", path, button)
			}
		}
		if handler.MatchString(body) || strings.Contains(body, "javascript:") {
			t.Errorf("%s: page carries inline script", path)
		}
		// Menus and disclosures open by themselves.
		if !strings.HasPrefix(path, "visitor ") && !strings.Contains(body, "<details") {
			t.Errorf("%s: navbar menus are not <details>", path)
		}
	}
	if forms < 20 || enhanced < 5 {
		t.Fatalf("only %d forms and %d HTMX elements seen: the check looks at too little", forms, enhanced)
	}
	// The only scripts a page loads are those of the site (smart.js only on
	// the smart import tab); inline is the theme snippet alone.
	script := regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`)
	for path, body := range pages {
		var sources []string
		for _, m := range script.FindAllStringSubmatch(body, -1) {
			if src := regexp.MustCompile(`src="([^"?]*)`).FindStringSubmatch(m[1]); src != nil {
				sources = append(sources, src[1])
			} else if !strings.Contains(m[2], "data-theme") {
				t.Errorf("%s: inline script that is not the theme snippet", path)
			}
		}
		for _, src := range sources {
			allowed := src == "/static/js/htmx.min.js" || src == "/static/js/app.js" || src == "/static/js/upload.js" ||
				(src == "/static/js/smart.js" && strings.HasSuffix(path, templates.SmartImportPath))
			if !allowed {
				t.Errorf("%s: loads script %q", path, src)
			}
		}
	}
}
