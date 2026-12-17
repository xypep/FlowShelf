package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
)

// addSearchable files an entry whose description and tags carry a keyword.
func addSearchable(t *testing.T, srv *Server, owner string, category int64, title string, visibility store.EntryVisibility, publish bool) int64 {
	t.Helper()
	id, err := srv.entries.Create(context.Background(), subjectOf(t, srv, owner), entries.Input{
		CategoryID: category, Title: title, Visibility: visibility, Publish: publish, Form: url.Values{},
		Description: "Everything here mentions the **moonstone**.", Tags: "moontag",
	})
	if err != nil {
		t.Fatalf("create entry %q: %v", title, err)
	}
	return id
}

func searchBody(c *client, query string) string {
	return c.get("/search?q=" + url.QueryEscape(query)).Body.String()
}

func TestSearchPageNeedsAnAccountOnPrivateInstances(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	anon := newClient(t, srv.Handler())
	rec := anon.get("/search?q=moonstone")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anonymous search on a private instance = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if strings.Contains(anon.get("/login").Body.String(), `href="/search"`) {
		t.Error("the sign-in page of a private instance links to the search")
	}
	member := signedIn(t, srv, "vera")
	rec = member.get("/search")
	if rec.Code != http.StatusOK {
		t.Fatalf("search page = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`role="search"`, `type="search"`, `name="q"`, `<label class="label" for="q">`, `href="/search"`, `aria-label="Search"`} {
		if !strings.Contains(body, want) {
			t.Errorf("search page lacks %s", want)
		}
	}
	if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("search page of a private instance: X-Robots-Tag = %q", got)
	}
}

func TestSearchAndUnlistedPagesStayOutOfSearchEngines(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	public := addEntry(t, srv, "ulli", open, "public entry", store.EntryPublic, true)
	unlisted := addEntry(t, srv, "ulli", open, "unlisted entry", store.EntryUnlisted, true)
	private := addEntry(t, srv, "ulli", open, "private entry", store.EntryPrivate, true)
	draft := addEntry(t, srv, "ulli", open, "draft entry", store.EntryPublic, false)

	anon := newClient(t, srv.Handler())
	for target, want := range map[string]string{
		"/search":              "noindex",
		"/search?q=entry":      "noindex",
		entryURL(unlisted, ""): "noindex",
		entryURL(public, ""):   "", // the one kind of entry page a search engine may list
		"/c/open":              "",
	} {
		rec := anon.get(target)
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d", target, rec.Code)
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != want {
			t.Errorf("%s: X-Robots-Tag = %q, want %q", target, got, want)
		}
	}
	owner := signedIn(t, srv, "ulli")
	for _, id := range []int64{private, draft} {
		if got := owner.get(entryURL(id, "")).Header().Get("X-Robots-Tag"); got != "noindex" {
			t.Errorf("entry %d: X-Robots-Tag = %q, want noindex", id, got)
		}
	}
}

// The DoD case at the HTTP level: a private entry never shows up, whichever
// word is searched, and neither does anything else the listing rule hides.
func TestSearchNeverShowsHiddenEntries(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	members := addCategory(t, srv, 0, "Members", store.CategoryMembers)
	staff := addCategory(t, srv, 0, "Staff", store.CategoryRoles, store.RoleModerator)

	addSearchable(t, srv, "ulli", open, "public-entry", store.EntryPublic, true)
	addSearchable(t, srv, "ulli", open, "unlisted-entry", store.EntryUnlisted, true)
	addSearchable(t, srv, "ulli", open, "private-entry", store.EntryPrivate, true)
	addSearchable(t, srv, "ulli", open, "draft-entry", store.EntryPublic, false)
	addSearchable(t, srv, "ulli", members, "members-entry", store.EntryPublic, true)
	addSearchable(t, srv, adminName, staff, "staff-entry", store.EntryPublic, true)
	all := []string{"public-entry", "unlisted-entry", "private-entry", "draft-entry", "members-entry", "staff-entry"}

	cases := []struct {
		who  string // "" is a visitor without an account
		sees []string
	}{
		{"", []string{"public-entry"}},
		{"vera", []string{"public-entry", "members-entry"}},
		{"olga", []string{"public-entry", "members-entry"}},
		{"ulli", []string{"public-entry", "unlisted-entry", "private-entry", "draft-entry", "members-entry"}},
		// Staff find what members find (D-48): others' drafts, private and
		// unlisted entries reach them by link and in moderation only.
		{"mona", []string{"public-entry", "members-entry", "staff-entry"}},
		{adminName, []string{"public-entry", "members-entry", "staff-entry"}},
	}
	for _, tc := range cases {
		c := newClient(t, srv.Handler())
		name := "visitor"
		if tc.who != "" {
			c, name = signedIn(t, srv, tc.who), tc.who
		}
		allowed := map[string]bool{}
		for _, title := range tc.sees {
			allowed[title] = true
		}
		// By description, by tag, by the owner's name, by the beginning of
		// a word and by the title of each entry itself.
		queries := append([]string{"moonstone", "moontag", "moon", "entry"}, all...)
		for _, query := range queries {
			body := searchBody(c, query)
			for _, title := range all {
				// Only the result link counts: the query is echoed in the field.
				listed := strings.Contains(body, `<span class="row-link-title">`+title+`</span>`)
				matches := query == title || !strings.HasSuffix(query, "-entry")
				if want := allowed[title] && matches; listed != want {
					t.Errorf("%s searching %q: %s listed = %v, want %v", name, query, title, listed, want)
				}
			}
		}
		// The count never gives a hidden entry away.
		body := searchBody(c, "moonstone")
		want := fmt.Sprintf("%d entries for", len(tc.sees))
		if len(tc.sees) == 1 {
			want = "1 entry for"
		}
		if !strings.Contains(body, want) {
			t.Errorf("%s: result heading lacks %q", name, want)
		}
	}

	// Nothing found reads the same whether the entry is hidden or does not exist.
	anon := newClient(t, srv.Handler())
	hidden, missing := searchBody(anon, "private-entry"), searchBody(anon, "nothing-entry")
	if !strings.Contains(hidden, "No entries match") || !strings.Contains(missing, "No entries match") {
		t.Error("no empty state for a search without hits")
	}
	if strings.ReplaceAll(hidden, "private-entry", "X") != strings.ReplaceAll(missing, "nothing-entry", "X") {
		t.Error("the page for a hidden entry differs from the page for a missing one")
	}
}

func TestSearchResultsPage(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	mods := addCategory(t, srv, games, "Mods", store.CategoryInherit)
	id := addSearchable(t, srv, "ulli", mods, "Lunar base", store.EntryPublic, true)
	c := signedIn(t, srv, "vera")

	body := searchBody(c, "moonstone")
	for _, want := range []string{
		`value="moonstone"`,                    // the query stays in the field
		`href="` + entryURL(id, "") + `"`,      // link to the entry
		`<mark>moonstone</mark>`,               // the hit is marked in the snippet
		`Games / Mods`,                         // where the entry is filed
		`1 entry for “moonstone”`,              // count
		`<title>Search: moonstone · FlowShelf`, // tab title
		`aria-current="page"`,                  // the navbar's search link is current
	} {
		if !strings.Contains(body, want) {
			t.Errorf("results page lacks %s", want)
		}
	}
	if strings.Contains(body, "**") {
		t.Error("Markdown marks show up in the snippet")
	}

	// Without a query: just the form, no results and no empty state.
	body = c.get("/search").Body.String()
	if strings.Contains(body, "row-link") || strings.Contains(body, "No entries match") {
		t.Error("the empty search page shows results")
	}
	if !strings.Contains(body, " autofocus") {
		t.Error("the empty search page does not focus the field")
	}
	// Blank and unsearchable queries.
	if body := searchBody(c, "   "); strings.Contains(body, "No entries match") {
		t.Error("a blank query is treated as a search")
	}
	if body := searchBody(c, "***"); !strings.Contains(body, "No entries match “***”") {
		t.Error("a query without words has no empty state")
	}
}

func TestSearchEscapesTheQuery(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addSearchable(t, srv, "ulli", games, "Lunar base", store.EntryPublic, true)
	c := signedIn(t, srv, "vera")

	attacks := []string{
		`<script>alert(1)</script>`, `"><img src=x onerror=alert(1)>`, `' OR 1=1 --`, `moonstone" OR "x`,
		`title:lunar`, `NEAR(lunar base)`, `lunar*`, `"`, `""`, `(`, `\`, "\x00", strings.Repeat("a ", 400),
	}
	for _, attack := range attacks {
		rec := c.get("/search?q=" + url.QueryEscape(attack))
		if rec.Code != http.StatusOK {
			t.Errorf("search %q = %d, want 200", attack, rec.Code)
			continue
		}
		body := rec.Body.String()
		if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") {
			t.Errorf("search %q is echoed without escaping", attack)
		}
	}
	// A long query is cut, not rejected.
	body := searchBody(c, strings.Repeat("x", 500))
	if strings.Contains(body, strings.Repeat("x", 101)) {
		t.Error("an overlong query is echoed in full")
	}
}

func TestSearchPaging(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	for i := range entries.DefaultPerPage + 3 {
		addSearchable(t, srv, "ulli", games, fmt.Sprintf("Crater %02d", i), store.EntryPublic, true)
	}
	c := signedIn(t, srv, "vera")

	first := searchBody(c, "moon stone moonstone")
	if strings.Contains(first, "row-link-title") {
		t.Fatal("all words must occur: \"stone\" alone is in no entry")
	}
	first = searchBody(c, "moonstone crater")
	if got := strings.Count(first, `class="row-link-title"`); got != entries.DefaultPerPage {
		t.Errorf("first page lists %d entries, want %d", got, entries.DefaultPerPage)
	}
	next := `href="/search?q=moonstone+crater&amp;page=2"`
	if !strings.Contains(first, next) || !strings.Contains(first, "Page 1 of 2") {
		t.Errorf("first page lacks the link to the second (%s)", next)
	}
	second := c.get("/search?q=moonstone+crater&page=2").Body.String()
	if got := strings.Count(second, `class="row-link-title"`); got != 3 {
		t.Errorf("second page lists %d entries, want 3", got)
	}
	if !strings.Contains(second, `href="/search?q=moonstone+crater"`) {
		t.Error("second page lacks the link back to the first")
	}
}

func TestSearchFollowsEntryChanges(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	owner := signedIn(t, srv, "ulli")
	reader := signedIn(t, srv, "vera")

	form := entryForm(games, "Comet tracker", "publish")
	form.Set("visibility", "public")
	form.Set("description", "Follows the *perihelion*.")
	form.Set("tags", "astronomy")
	if rec := owner.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	id := lastEntryID(t, srv)
	for _, query := range []string{"comet", "perihelion", "astronomy", "ulli"} {
		if !strings.Contains(searchBody(reader, query), "Comet tracker") {
			t.Errorf("new entry not found by %q", query)
		}
	}

	form.Set("title", "Meteor tracker")
	form.Set("visibility", "private")
	if rec := owner.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d", rec.Code)
	}
	if body := searchBody(reader, "tracker"); strings.Contains(body, "row-link-title") {
		t.Error("an entry made private is still found by others")
	}
	if !strings.Contains(searchBody(owner, "meteor"), "Meteor tracker") {
		t.Error("the owner does not find the changed entry")
	}
	if strings.Contains(searchBody(owner, "comet"), "row-link-title") {
		t.Error("the old title is still found")
	}

	if rec := owner.post(entryURL(id, "delete"), url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d", rec.Code)
	}
	if strings.Contains(searchBody(owner, "meteor"), "row-link-title") {
		t.Error("a deleted entry is still found")
	}
}

func TestHousekeepingRepairsTheSearchIndex(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addSearchable(t, srv, "ulli", games, "Lunar base", store.EntryPublic, true)
	if _, err := srv.db.Exec("DELETE FROM entry_search"); err != nil {
		t.Fatal(err)
	}
	c := signedIn(t, srv, "vera")
	if strings.Contains(searchBody(c, "lunar"), "row-link-title") {
		t.Fatal("an emptied index still finds the entry")
	}
	srv.housekeeping(context.Background())
	if !strings.Contains(searchBody(c, "lunar"), "Lunar base") {
		t.Error("housekeeping did not rebuild the search index")
	}
}

func TestVisitorsOfPublicInstancesMaySearch(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addSearchable(t, srv, "ulli", games, "Lunar base", store.EntryPublic, true)
	anon := newClient(t, srv.Handler())
	if body := anon.get("/").Body.String(); !strings.Contains(body, `href="/search"`) {
		t.Error("visitors of a public instance get no search link")
	}
	if !strings.Contains(searchBody(anon, "lunar"), "Lunar base") {
		t.Error("a visitor does not find a public entry")
	}
}
