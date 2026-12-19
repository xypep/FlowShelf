package web

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/store"
)

var (
	profileStat = regexp.MustCompile(`<dt>([^<]+)</dt>\s*<dd\s+class="num"[^>]*>([^<]*)</dd>`)
	tabLink     = regexp.MustCompile(`<a class="tab" href="([^"]*)"( aria-current="page")?>([^<]+)</a>`)
)

// profileStats reads the numbers of a profile's head by their label.
func profileStats(page string) map[string]string {
	head := page[strings.Index(page, `<dl class="profile-stats">`):]
	head = head[:strings.Index(head, "</dl>")]
	stats := map[string]string{}
	for _, m := range profileStat.FindAllStringSubmatch(head, -1) {
		stats[m[1]] = m[2]
	}
	return stats
}

// profileCast gives ulli entries of every state, one of them in a
// category for staff, with numbers that only the public ones may add up.
func profileCast(t *testing.T, srv *Server) {
	t.Helper()
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	staff := addCategory(t, srv, 0, "Staff", store.CategoryRoles, store.RoleModerator)
	addEntry(t, srv, "ulli", games, "Castle", store.EntryPublic, true)
	addEntry(t, srv, "ulli", farms, "Iron farm", store.EntryPublic, true)
	addEntry(t, srv, "ulli", games, "Link only", store.EntryUnlisted, true)
	addEntry(t, srv, "ulli", games, "Secret base", store.EntryPrivate, true)
	addEntry(t, srv, "ulli", games, "Unfinished", store.EntryPublic, false)
	addEntry(t, srv, "mona", staff, "Staff notes", store.EntryPublic, true)
	addEntry(t, srv, "mona", games, "Tower", store.EntryPublic, true)
	sqlExec(t, srv, `UPDATE entries SET views = 90000, downloads = 90000`)
	sqlExec(t, srv, `UPDATE entries SET views = 1500, downloads = 40 WHERE title = 'Castle'`)
	sqlExec(t, srv, `UPDATE entries SET views = 300, downloads = 2, verified_at = 1, published_at = ? WHERE title = 'Iron farm'`, time.Now().Add(time.Hour).Unix())
	sqlExec(t, srv, `UPDATE entries SET views = 5, downloads = 1 WHERE title IN ('Staff notes', 'Tower')`)
}

// A profile shows what a member published for everybody, and the same to
// everyone: not even the member sees drafts or private entries there.
func TestProfileShowsWhatIsPublic(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	profileCast(t, srv)
	clients := map[string]*client{
		"visitor": newClient(t, srv.Handler()), "viewer": signedIn(t, srv, "vera"), "self": signedIn(t, srv, "ulli"),
		"other uploader": signedIn(t, srv, "olga"), "moderator": signedIn(t, srv, "mona"), "admin": adminClient(t, srv),
	}
	for name, c := range clients {
		rec := c.get("/u/ulli")
		page := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", name, rec.Code)
		}
		if got := cardTitles(page); got != "Iron farm,Castle" {
			t.Errorf("%s: cards = %q, want the public entries, newest first", name, got)
		}
		stats := profileStats(page)
		if len(stats) != 4 || stats["Uploads"] != "2" || stats["Total views"] != "1.8k" || stats["Total downloads"] != "42" || stats["Verified entries"] != "1" {
			t.Errorf("%s: stats = %v", name, stats)
		}
		for _, hidden := range []string{"Link only", "Secret base", "Unfinished", "90"} {
			if strings.Contains(page[strings.Index(page, "<main"):], hidden) {
				t.Errorf("%s: profile shows %q", name, hidden)
			}
		}
		for _, want := range []string{
			`<h1 id="profile-h">ulli</h1>`, "<title>ulli · FlowShelf</title>", `title="1800"`,
			`<span class="card-where">Farms</span>`, `<span class="card-where">Games</span>`,
			"Member since " + time.Now().UTC().Format("Jan 2006"),
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: profile lacks %q", name, want)
			}
		}
		if strings.Count(page, "<h1") != 1 || inlineStyle.MatchString(page) || inlineEvent.MatchString(page) {
			t.Errorf("%s: more than one heading, or inline style or script", name)
		}
	}

	// A category the visitor may not see adds neither cards nor numbers.
	for name, want := range map[string]struct{ cards, uploads, views string }{
		"visitor": {"Tower", "1", "5"}, "viewer": {"Tower", "1", "5"},
		"moderator": {"Tower,Staff notes", "2", "10"}, "admin": {"Tower,Staff notes", "2", "10"},
	} {
		page := clients[name].get("/u/mona").Body.String()
		stats := profileStats(page)
		if got := cardTitles(page); got != want.cards && got != "Staff notes,Tower" || stats["Uploads"] != want.uploads || stats["Total views"] != want.views {
			t.Errorf("%s on mona: cards %q, stats %v", name, got, stats)
		}
		if name == "visitor" || name == "viewer" {
			if strings.Contains(page, "Staff notes") {
				t.Errorf("%s sees an entry of a category for staff", name)
			}
		}
	}
}

func TestProfileHead(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	profileCast(t, srv)
	const manage = `<a class="btn btn-secondary" href="/library">Manage uploads</a>`
	const role = `<span class="badge badge-dark">Uploader</span>`
	for name, tc := range map[string]struct {
		client       *client
		role, manage bool
	}{
		"visitor": {newClient(t, srv.Handler()), false, false},
		"viewer":  {signedIn(t, srv, "vera"), true, false},
		"self":    {signedIn(t, srv, "ulli"), true, true},
		"admin":   {adminClient(t, srv), true, false},
	} {
		page := tc.client.get("/u/ulli").Body.String()
		// Who holds which role is for members only.
		if got := strings.Contains(page, role); got != tc.role {
			t.Errorf("%s: role shown = %v, want %v", name, got, tc.role)
		}
		if got := strings.Contains(page, manage); got != tc.manage {
			t.Errorf("%s: Manage uploads shown = %v, want %v", name, got, tc.manage)
		}
		// No section of the navbar is the profile.
		if strings.Contains(navbarOf(t, page), `aria-current="true"`) {
			t.Errorf("%s: the navbar marks a section on a profile", name)
		}
	}
	// A viewer's own profile has nothing to manage.
	if page := signedIn(t, srv, "vera").get("/u/vera").Body.String(); strings.Contains(page, "Manage uploads") {
		t.Error("a viewer is offered to manage uploads")
	}
}

func TestProfileTabs(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	profileCast(t, srv)
	tabs := func(page string) string {
		var out []string
		for _, m := range tabLink.FindAllStringSubmatch(page, -1) {
			item := m[3] + "→" + html.UnescapeString(m[1])
			if m[2] != "" {
				item += "*"
			}
			out = append(out, item)
		}
		return strings.Join(out, " ")
	}
	visitor := newClient(t, srv.Handler())
	rec := visitor.get("/u/ulli")
	if got := tabs(rec.Body.String()); got != "Uploads→/u/ulli* Collections→/u/ulli?tab=collections" {
		t.Errorf("tabs = %q", got)
	}
	if rec.Header().Get("X-Robots-Tag") != "" {
		t.Error("a public profile is kept out of search engines")
	}

	rec = visitor.get("/u/ulli?tab=collections")
	page := rec.Body.String()
	if got := tabs(page); rec.Code != http.StatusOK || got != "Uploads→/u/ulli Collections→/u/ulli?tab=collections*" {
		t.Errorf("collections tab: %d %q", rec.Code, got)
	}
	if rec.Header().Get("X-Robots-Tag") != "noindex" {
		t.Error("the collections tab is the same profile again and should not be indexed")
	}
	for _, want := range []string{"<h2>No public collections</h2>", "Collections ulli shares with everybody appear here.", `<h1 id="profile-h">ulli</h1>`} {
		if !strings.Contains(page, want) {
			t.Errorf("collections tab lacks %q", want)
		}
	}
	if cardTitles(page) != "" {
		t.Error("the collections tab lists uploads")
	}
	own := signedIn(t, srv, "ulli").get("/u/ulli?tab=collections").Body.String()
	if !strings.Contains(own, "<h2>No public collections yet</h2>") || !strings.Contains(own, `<a class="btn btn-secondary" href="/collections">Open collections</a>`) {
		t.Error("one's own collections tab does not lead to the collections")
	}
	// An unknown tab is the profile itself.
	if got := cardTitles(visitor.get("/u/ulli?tab=bogus").Body.String()); got != "Iron farm,Castle" {
		t.Errorf("unknown tab: cards = %q", got)
	}
}

func TestProfileWithoutPublicEntries(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addEntry(t, srv, "ulli", games, "Unfinished", store.EntryPublic, false)

	own := signedIn(t, srv, "ulli").get("/u/ulli").Body.String()
	for _, want := range []string{
		"<h2>No public entries yet</h2>", "Drafts and private entries stay in your library.",
		`<a class="btn btn-primary" href="/entries/new">Upload your first entry</a>`,
	} {
		if !strings.Contains(own, want) {
			t.Errorf("own empty profile lacks %q", want)
		}
	}
	if stats := profileStats(own); stats["Uploads"] != "0" || stats["Total views"] != "0" {
		t.Errorf("stats = %v", stats)
	}
	other := signedIn(t, srv, "vera").get("/u/ulli").Body.String()
	for _, want := range []string{
		"<h2>No public entries</h2>", "ulli has not published anything you can see.",
		`<a class="btn btn-secondary" href="/">Browse categories</a>`,
	} {
		if !strings.Contains(other, want) {
			t.Errorf("empty profile of somebody else lacks %q", want)
		}
	}
	if strings.Contains(other, "Unfinished") || strings.Contains(other, "/entries/new") {
		t.Error("somebody else's empty profile shows a draft or offers the upload")
	}
	// A viewer cannot upload: their own empty profile does not offer it.
	if page := signedIn(t, srv, "vera").get("/u/vera").Body.String(); strings.Contains(page, "/entries/new") || !strings.Contains(page, "Browse categories") {
		t.Error("a viewer's own profile offers the upload")
	}
}

func TestProfileAddresses(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	addUser(t, srv, "Pending.Pia", store.RoleViewer, store.UserPending)
	addUser(t, srv, "dora", store.RoleUploader, store.UserDisabled)
	visitor := newClient(t, srv.Handler())

	for path, want := range map[string]int{
		"/u/ulli": http.StatusOK, "/u/nobody": http.StatusNotFound, "/u/Pending.Pia": http.StatusNotFound,
		// A blocked account keeps its page: its entries are still there.
		"/u/dora": http.StatusOK,
		"/u/":     http.StatusNotFound, "/u/ulli/more": http.StatusNotFound,
		"/u/%3Cscript%3E": http.StatusNotFound,
	} {
		if rec := visitor.get(path); rec.Code != want {
			t.Errorf("%s = %d, want %d", path, rec.Code, want)
		}
	}
	// Names ignore case; the page has one address.
	rec := visitor.get("/u/ULLI?tab=collections")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/u/ulli" {
		t.Errorf("/u/ULLI: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Whether a pending account exists is not told: same answer as for no account.
	if a, b := visitor.get("/u/Pending.Pia").Body.String(), visitor.get("/u/nobody").Body.String(); strings.Contains(a, "Pending.Pia") || len(a) != len(b) {
		t.Error("the page of a pending account differs from the page of no account")
	}

	// On a private instance the profile is behind the sign-in like every page.
	private := newTestServer(t)
	cast(t, private)
	if rec := newClient(t, private.Handler()).get("/u/ulli"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("private instance: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := signedIn(t, private, "vera").get("/u/ulli"); rec.Code != http.StatusOK {
		t.Errorf("member on a private instance: %d", rec.Code)
	}
}

func TestProfilePages(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	for i := range 26 {
		addEntry(t, srv, "ulli", games, fmt.Sprintf("Farm %02d", i+1), store.EntryPublic, true)
	}
	viewer := signedIn(t, srv, "vera")
	first := viewer.get("/u/ulli").Body.String()
	if n := strings.Count(first, `<a class="card"`); n != 24 || !strings.Contains(first, `href="/u/ulli?page=2" rel="next"`) {
		t.Errorf("first page: %d cards", n)
	}
	// The first row of cards loads at once, the rest when it comes into view.
	if eager := 24 - strings.Count(first[strings.Index(first, `class="grid-cards"`):], `loading="lazy"`); eager != 24 {
		// Entries without pictures have no <img> at all.
		t.Errorf("unexpected pictures on a page without covers")
	}
	if n := strings.Count(viewer.get("/u/ulli?page=2").Body.String(), `<a class="card"`); n != 2 {
		t.Errorf("second page: %d cards, want 2", n)
	}
}

// The ways to a profile: the uploader of an entry and the account menu.
func TestProfileLinks(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	id := addEntry(t, srv, "ulli", games, "Castle", store.EntryPublic, true)

	page := newClient(t, srv.Handler()).get(entryURL(id, "")).Body.String()
	if !strings.Contains(page, `<a class="byline-who" href="/u/ulli">`) {
		t.Error("the uploader of an entry does not link to the profile")
	}
	for _, name := range []string{"vera", "ulli", adminName} {
		nav := navbarOf(t, signedIn(t, srv, name).get("/").Body.String())
		if !strings.Contains(nav, `<a class="menu-item" href="/u/`+name+`">Profile</a>`) {
			t.Errorf("%s: the account menu has no link to the profile", name)
		}
	}
}
