package web

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/store"
)

var (
	shelfLink  = regexp.MustCompile(`<a class="segment" href="([^"]*)"( aria-current="page")?>\s*([A-Za-z]+)\s*<span class="segment-count num">(\d+)</span>`)
	libraryRow = regexp.MustCompile(`<span class="cell-title">([^<]*)</span>`)
)

// shelvesOf reads the library's filter: "All=5* Public=2 …", the chosen
// shelf starred, and the address of each segment by its label.
func shelvesOf(page string) (string, map[string]string) {
	var line []string
	urls := map[string]string{}
	for _, m := range shelfLink.FindAllStringSubmatch(page, -1) {
		item := m[3] + "=" + m[4]
		if m[2] != "" {
			item += "*"
		}
		line = append(line, item)
		urls[m[3]] = html.UnescapeString(m[1])
	}
	return strings.Join(line, " "), urls
}

// libraryTitles lists the entries of the library's table in order.
func libraryTitles(page string) string {
	var titles []string
	for _, m := range libraryRow.FindAllStringSubmatch(page, -1) {
		titles = append(titles, html.UnescapeString(m[1]))
	}
	return strings.Join(titles, ",")
}

// libraryCast files entries of every state for ulli and one of olga.
func libraryCast(t *testing.T, srv *Server) int64 {
	t.Helper()
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addEntry(t, srv, "ulli", games, "Iron farm", store.EntryPublic, true)
	addEntry(t, srv, "ulli", games, "Gold farm", store.EntryPublic, true)
	addEntry(t, srv, "ulli", games, "Secret base", store.EntryPrivate, true)
	addEntry(t, srv, "ulli", games, "Iron draft", store.EntryPublic, false)
	addEntry(t, srv, "olga", games, "Iron door of olga", store.EntryPublic, true)
	return games
}

func TestLibraryShelves(t *testing.T) {
	srv := newTestServer(t)
	games := libraryCast(t, srv)
	owner := signedIn(t, srv, "ulli")

	page := owner.get("/library").Body.String()
	line, urls := shelvesOf(page)
	// No unlisted entry yet: that shelf takes no room.
	if line != "All=4* Public=2 Private=1 Drafts=1" {
		t.Errorf("shelves = %q", line)
	}
	if got := libraryTitles(page); got != "Iron draft,Secret base,Gold farm,Iron farm" {
		t.Errorf("all = %q", got)
	}
	for label, want := range map[string]string{
		"All": "Iron draft,Secret base,Gold farm,Iron farm", "Public": "Gold farm,Iron farm",
		"Private": "Secret base", "Drafts": "Iron draft",
	} {
		rec := owner.get(urls[label])
		body := rec.Body.String()
		if rec.Code != http.StatusOK || libraryTitles(body) != want {
			t.Errorf("%s (%s): %d %q, want %q", label, urls[label], rec.Code, libraryTitles(body), want)
		}
		// Exactly the chosen segment is marked.
		line, _ := shelvesOf(body)
		if strings.Count(line, "*") != 1 || !regexp.MustCompile(label+`=\d+\*`).MatchString(line) {
			t.Errorf("%s: shelves = %q", label, line)
		}
	}
	if urls["All"] != "/library" || urls["Drafts"] != "/library?show=draft" {
		t.Errorf("addresses = %v", urls)
	}

	// With an unlisted entry the shelf appears, between Public and Private.
	addEntry(t, srv, "ulli", games, "Link only", store.EntryUnlisted, true)
	page = owner.get("/library?show=unlisted").Body.String()
	if line, _ := shelvesOf(page); line != "All=5 Public=2 Unlisted=1* Private=1 Drafts=1" {
		t.Errorf("shelves with unlisted = %q", line)
	}
	if got := libraryTitles(page); got != "Link only" {
		t.Errorf("unlisted = %q", got)
	}
	// An unknown shelf is all of them, never an error.
	for _, bogus := range []string{"bogus", "drafts", "' OR 1=1 --", "PUBLIC"} {
		rec := owner.get("/library?show=" + url.QueryEscape(bogus))
		if line, _ := shelvesOf(rec.Body.String()); rec.Code != http.StatusOK || !strings.HasPrefix(line, "All=5*") {
			t.Errorf("show=%q: %d %q", bogus, rec.Code, line)
		}
	}
	// Nobody else's entries, whatever the shelf; staff included.
	for _, name := range []string{"olga", "mona", adminName} {
		for _, show := range []string{"", "?show=private", "?show=draft", "?q=iron"} {
			if body := signedIn(t, srv, name).get("/library" + show).Body.String(); strings.Contains(body, "Secret base") || strings.Contains(body, "Iron draft") {
				t.Errorf("%s /library%s lists ulli's entries", name, show)
			}
		}
	}
}

func TestLibraryTable(t *testing.T) {
	srv := newTestServer(t)
	libraryCast(t, srv)
	sqlExec(t, srv, `UPDATE entries SET views = 4812, downloads = 1234 WHERE title = 'Iron farm'`)
	sqlExec(t, srv, `UPDATE entries SET views = 7 WHERE title = 'Gold farm'`)
	owner := signedIn(t, srv, "ulli")
	page := owner.get("/library").Body.String()

	for _, want := range []string{
		`<a class="btn btn-primary" href="/entries/new">New entry</a>`,
		`<th scope="col">Entry</th>`, `<th scope="col">Visibility</th>`, `<th scope="col" class="num">Views</th>`,
		`<th scope="col" class="num">Downloads</th>`, `<th scope="col">Updated</th>`,
		`<span class="visually-hidden">Actions</span>`,
		`<td class="cell-fit num" data-label="Views">4.8k</td>`, `<td class="cell-fit num" data-label="Downloads">1.2k</td>`,
		`<td class="cell-fit num" data-label="Views">7</td>`,
		`<span class="badge badge-dark">Private</span>`, `<span class="badge badge-dashed">Draft</span>`, `<span class="badge">Public</span>`,
		`<p class="library-summary num">Showing 4 of 4</p>`,
		`<label class="visually-hidden" for="library-q">Search your uploads</label>`,
		`aria-label="Filter by visibility"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("library lacks %q", want)
		}
	}
	// A draft was never open to anybody: a dash, not a zero.
	draft := page[strings.Index(page, "Iron draft"):]
	draft = draft[:strings.Index(draft, "</tr>")]
	if strings.Count(draft, ">–</td>") != 2 {
		t.Errorf("draft row = %s", draft)
	}
	// Each row links to the entry and to its form; nothing is styled or scripted inline.
	if n := strings.Count(page, `<a class="library-entry" href="/e/`); n != 4 {
		t.Errorf("%d entry links, want 4", n)
	}
	if n := strings.Count(page, `aria-label="Edit `); n != 4 {
		t.Errorf("%d edit links, want 4", n)
	}
	if inlineStyle.MatchString(page) || inlineEvent.MatchString(page) {
		t.Error("inline style or event handler")
	}
	if strings.Count(page, "<h1") != 1 {
		t.Error("the library needs exactly one <h1>")
	}
	// Export is offered once it exists.
	if strings.Contains(page, "Export as ZIP") {
		t.Error(`library shows "Export as ZIP"`)
	}
	// Sync exists (phase 6): every row says how it is doing; none of these
	// entries follows a repository.
	if !strings.Contains(page, `<th scope="col">Sync</th>`) {
		t.Error("the table has no Sync column")
	}
	if n := strings.Count(page, `<td class="cell-fit" data-label="Sync"><span class="sync-off">Off</span></td>`); n != 4 {
		t.Errorf("%d rows say that sync is off, want 4", n)
	}
}

func TestLibrarySearch(t *testing.T) {
	srv := newTestServer(t)
	libraryCast(t, srv)
	owner := signedIn(t, srv, "ulli")

	rec := owner.get("/library?q=iron")
	page := rec.Body.String()
	if got := libraryTitles(page); rec.Code != http.StatusOK || got != "Iron draft,Iron farm" && got != "Iron farm,Iron draft" {
		t.Fatalf("q=iron: %d %q", rec.Code, got)
	}
	// The numbers of the shelves stay; their addresses keep the search.
	line, urls := shelvesOf(page)
	if line != "All=4* Public=2 Private=1 Drafts=1" || urls["Drafts"] != "/library?q=iron&show=draft" || urls["All"] != "/library?q=iron" {
		t.Errorf("shelves = %q, %v", line, urls)
	}
	for _, want := range []string{
		`name="q" value="iron"`, `<p class="library-summary num">Showing 2 of 2</p>`,
		`hx-get="/library"`, `hx-target="#library-results"`, `hx-select="#library-results"`, `hx-select-oob="#library-shelves"`, `hx-push-url="true"`,
		`<div id="library-results"`, `id="library-shelves"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("searched library lacks %q", want)
		}
	}
	// Shelf and search together; the form remembers the shelf.
	page = owner.get(urls["Drafts"]).Body.String()
	if got := libraryTitles(page); got != "Iron draft" {
		t.Errorf("drafts with q=iron: %q", got)
	}
	if !strings.Contains(page, `<input type="hidden" name="show" value="draft">`) {
		t.Error("the search form forgets the shelf")
	}

	// Nothing found: a neutral message with one way out.
	page = owner.get("/library?q=zzz").Body.String()
	for _, want := range []string{
		"<h2>No entries match “zzz”</h2>", `<a class="btn btn-secondary" href="/library">Clear search</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("empty search lacks %q", want)
		}
	}
	if strings.Contains(page, "library-summary") || strings.Contains(page, "<table") {
		t.Error("an empty search still shows a table")
	}
	page = owner.get("/library?q=gold&show=private").Body.String()
	if !strings.Contains(page, `<a class="btn btn-secondary" href="/library?q=gold">Search all entries</a>`) {
		t.Error("an empty shelf search does not offer the search over all entries")
	}
	page = owner.get("/library?show=unlisted").Body.String()
	if !strings.Contains(page, "<h2>Nothing on this shelf</h2>") || !strings.Contains(page, `<a class="btn btn-secondary" href="/library">Show all entries</a>`) {
		t.Error("an empty shelf has no way back")
	}
	// What was typed is shown as text.
	page = owner.get(`/library?q=%3Cscript%3Ealert(1)%3C/script%3E`).Body.String()
	if strings.Contains(page, "<script>alert") || !strings.Contains(page, "&lt;script&gt;") {
		t.Error("the search words are not escaped")
	}
}

func TestLibraryPages(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	for i := range 26 {
		addEntry(t, srv, "ulli", games, fmt.Sprintf("Farm %02d", i+1), store.EntryPublic, i%2 == 0)
	}
	owner := signedIn(t, srv, "ulli")
	page := owner.get("/library").Body.String()
	if !strings.Contains(page, `<p class="library-summary num">Showing 1–24 of 26</p>`) || !strings.Contains(page, `href="/library?page=2" rel="next"`) {
		t.Error("first page: summary or link to the next page missing")
	}
	page = owner.get("/library?page=2").Body.String()
	if !strings.Contains(page, `<p class="library-summary num">Showing 25–26 of 26</p>`) || strings.Count(page, `class="library-entry"`) != 2 {
		t.Error("second page: wrong summary or rows")
	}
	// Paging keeps shelf and search.
	page = owner.get("/library?show=draft&q=farm").Body.String()
	if !strings.Contains(page, `<p class="library-summary num">Showing 13 of 13</p>`) {
		t.Errorf("drafts: summary missing")
	}
	for range 12 {
		addEntry(t, srv, "ulli", games, "Farm more", store.EntryPublic, false)
	}
	page = owner.get("/library?show=draft&q=farm").Body.String()
	if !strings.Contains(page, `href="/library?q=farm&amp;show=draft&amp;page=2" rel="next"`) {
		t.Error("the pager drops shelf or search")
	}
}

func TestLibraryWithoutEntries(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	page := signedIn(t, srv, "ulli").get("/library").Body.String()
	for _, want := range []string{"<h2>No entries yet</h2>", `<a class="btn btn-primary" href="/entries/new">Upload your first entry</a>`} {
		if !strings.Contains(page, want) {
			t.Errorf("empty library lacks %q", want)
		}
	}
	// One primary action in the page, no filter over nothing.
	if strings.Contains(page, "New entry</a>") || strings.Contains(page, "library-shelves") || strings.Contains(page, "library-q") {
		t.Error("the empty library shows more than its one action")
	}
	page = signedIn(t, srv, "vera").get("/library").Body.String()
	if !strings.Contains(page, `<a class="btn btn-primary" href="/">Browse categories</a>`) || strings.Contains(page, "/entries/new") {
		t.Error("a viewer's empty library offers the wrong action")
	}
}

// Favorites and Collections exist as pages for every member. Empty, each
// says what belongs there and offers the one step that leads to it.
func TestFavoritesAndCollectionsPages(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	pages := map[string]struct{ heading, empty, action string }{
		"/favorites":   {"Favorites", "No favorites yet", `<a class="btn btn-primary" href="/">Browse categories</a>`},
		"/collections": {"Collections", "No collections yet", `<a class="btn btn-primary" href="/collections/new">Create collection</a>`},
	}
	for path, want := range pages {
		// Not for visitors: they are asked to sign in and come back.
		rec := newClient(t, srv.Handler()).get(path)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape(path) {
			t.Errorf("visitor %s: %d %q", path, rec.Code, rec.Header().Get("Location"))
		}
		for _, name := range []string{"vera", "ulli", "mona", adminName} {
			rec := signedIn(t, srv, name).get(path)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d", name, path, rec.Code)
			}
			for _, part := range []string{
				"<h1>" + want.heading + "</h1>", "<title>" + want.heading + " · FlowShelf</title>",
				"<h2>" + want.empty + "</h2>", want.action,
				`href="` + path + `" aria-current="true">` + want.heading + `</a>`,
			} {
				if !strings.Contains(body, part) {
					t.Errorf("%s %s lacks %q", name, path, part)
				}
			}
			if strings.Count(body, `aria-current="true"`) != 1 || strings.Count(body, "<h1") != 1 {
				t.Errorf("%s %s: section or heading not marked exactly once", name, path)
			}
			main := body[strings.Index(body, "<main"):]
			if n := strings.Count(main, "btn-primary"); n != 1 {
				t.Errorf("%s %s: %d primary buttons in the page, want 1", name, path, n)
			}
			if inlineStyle.MatchString(body) || inlineEvent.MatchString(body) {
				t.Errorf("%s %s: inline style or event handler", name, path)
			}
		}
	}
}

func TestNavbarListsThePagesOfAMember(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	link := regexp.MustCompile(`<a class="nav-item[^"]*" href="([^"]+)"`)
	for name, want := range map[string]string{
		"vera":    "/ /favorites /collections",
		"ulli":    "/ /library /favorites /collections",
		"mona":    "/ /library /favorites /collections",
		adminName: "/ /library /favorites /collections /stats /settings",
	} {
		var got []string
		for _, m := range link.FindAllStringSubmatch(navbarOf(t, signedIn(t, srv, name).get("/").Body.String()), -1) {
			got = append(got, m[1])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: navbar = %q, want %q", name, strings.Join(got, " "), want)
		}
	}
}

// The upload form belongs to no section of the navbar (as in the mockup):
// it is reached through the Upload button, from wherever one is.
func TestEntryFormMarksNoSection(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	id := addEntry(t, srv, "ulli", games, "Castle", store.EntryPublic, true)
	owner := signedIn(t, srv, "ulli")
	for _, path := range []string{"/entries/new", entryURL(id, "edit"), versionURL(id, "/new")} {
		rec := owner.get(path)
		if rec.Code != http.StatusOK || strings.Contains(navbarOf(t, rec.Body.String()), `aria-current="true"`) {
			t.Errorf("%s: status %d, or the navbar marks a section", path, rec.Code)
		}
	}
}
