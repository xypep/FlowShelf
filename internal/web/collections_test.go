package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/collections"
	"github.com/xypep/flowshelf/internal/store"
)

// shelf is the fixture of the favourite and collection tests: a public
// instance with the usual accounts, each signed in once, and entries by
// ulli in every state plus one by olga.
type shelf struct {
	t       *testing.T
	srv     *Server
	clients map[string]*client
	// open is public, link unlisted, secret private, sketch a draft (all
	// ulli's); gold is olga's public entry.
	open, link, secret, sketch, gold int64
}

func newShelf(t *testing.T) *shelf {
	t.Helper()
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	s := &shelf{t: t, srv: srv, clients: map[string]*client{"": newClient(t, srv.Handler())}}
	s.open = addEntry(t, srv, "ulli", games, "Iron Farm", store.EntryPublic, true)
	s.link = addEntry(t, srv, "ulli", games, "Hidden Gem", store.EntryUnlisted, true)
	s.secret = addEntry(t, srv, "ulli", games, "Secret Base", store.EntryPrivate, true)
	s.sketch = addEntry(t, srv, "ulli", games, "Sketch", store.EntryPublic, false)
	s.gold = addEntry(t, srv, "olga", games, "Gold Farm", store.EntryPublic, true)
	for _, name := range []string{"vera", "olga", "ulli", "mona", adminName} {
		s.clients[name] = signedIn(t, srv, name)
	}
	return s
}

// as returns the client of an account; "" is a visitor without one.
func (s *shelf) as(name string) *client { return s.clients[name] }

// page loads a page and fails unless it is shown.
func (s *shelf) page(name, target string) string {
	s.t.Helper()
	rec := s.as(name).get(target)
	if rec.Code != http.StatusOK {
		s.t.Fatalf("%s as %q: status %d", target, name, rec.Code)
	}
	return rec.Body.String()
}

// collect creates a collection through the service and puts entries in.
func (s *shelf) collect(owner, name string, public bool, entryIDs ...int64) int64 {
	s.t.Helper()
	who := subjectOf(s.t, s.srv, owner)
	id, err := s.srv.collections.Create(context.Background(), who, collections.Input{Name: name, Public: public})
	if err != nil {
		s.t.Fatalf("create collection %q: %v", name, err)
	}
	for i, entryID := range entryIDs {
		// Put in directly: a collection can hold what its owner can no
		// longer see. Later ones count as added later.
		sqlExec(s.t, s.srv, `INSERT INTO collection_entries (collection_id, entry_id, added_at) VALUES (?, ?, ?)`, id, entryID, 100+i)
	}
	return id
}

// column runs a query that returns one text column and joins the rows.
func (s *shelf) column(query string, args ...any) string {
	s.t.Helper()
	rows, err := s.srv.db.Query(query, args...)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			s.t.Fatal(err)
		}
		values = append(values, value)
	}
	return strings.Join(values, ",")
}

// favoritesOf lists the entries an account marked, by number.
func (s *shelf) favoritesOf(name string) string {
	return s.column(`SELECT f.entry_id FROM favorites f JOIN users u ON u.id = f.user_id WHERE u.username = ? ORDER BY f.entry_id`, name)
}

// held lists the entries in a collection, by number.
func (s *shelf) held(id int64) string {
	return s.column(`SELECT entry_id FROM collection_entries WHERE collection_id = ? ORDER BY entry_id`, id)
}

// names lists all collections as "owner/name/public".
func (s *shelf) names() string {
	return s.column(`SELECT u.username || '/' || c.name || '/' || c.public FROM collections c JOIN users u ON u.id = c.owner_id ORDER BY c.id`)
}

func collectionURL(id int64, action string) string {
	target := "/collections/" + strconv.FormatInt(id, 10)
	if action != "" {
		target += "/" + action
	}
	return target
}

func num(id int64) string { return strconv.FormatInt(id, 10) }

// tagWith finds the opening tag that contains marker and returns its
// attributes; nil when there is none.
func tagWith(body, marker string) map[string]string {
	tag := regexp.MustCompile(`<[a-z]+ [^>]*` + regexp.QuoteMeta(marker) + `[^>]*>`).FindString(body)
	if tag == "" {
		return nil
	}
	return attrs(tag)
}

// toastOf is the text of the message a page shows after a redirect.
func toastOf(body string) string {
	m := regexp.MustCompile(`<div class="toast[^"]*" role="[a-z]+"><p>([^<]*)</p>`).FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return m[1]
}

// follow loads the page a redirect points to.
func (s *shelf) follow(name string, rec interface {
	Header() http.Header
}) string {
	s.t.Helper()
	return s.page(name, rec.Header().Get("Location"))
}

// ---- Favourites ----------------------------------------------------------------

// The favourite button is a form of its own: it works as a plain POST
// and says in which state it is.
func TestFavoriteButton(t *testing.T) {
	s := newShelf(t)
	target := entryURL(s.open, "favorite")

	page := s.page("vera", entryURL(s.open, ""))
	form, button := tagWith(page, `id="favorite"`), tagWith(page, `id="favorite-button"`)
	if form["method"] != "post" || form["action"] != target || form["hx-post"] != target || form["hx-swap"] != "outerHTML" {
		t.Errorf("favourite form = %v", form)
	}
	if button["aria-pressed"] != "false" || button["title"] != "Add to favorites" || button["type"] != "submit" {
		t.Errorf("favourite button = %v", button)
	}
	if !strings.Contains(page, `<input type="hidden" name="on" value="1">`) || statsOf(page)["Favorites"] != "0" {
		t.Error("an unmarked entry should offer to mark it and count nobody")
	}

	rec := s.as("vera").post(target, url.Values{"on": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("marking = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.page("vera", entryURL(s.open, ""))
	button = tagWith(page, `id="favorite-button"`)
	if button["aria-pressed"] != "true" || button["title"] != "Remove from favorites" || !strings.Contains(page, `<input type="hidden" name="on" value="0">`) {
		t.Errorf("after marking: button %v", button)
	}
	if statsOf(page)["Favorites"] != "1" || s.favoritesOf("vera") != num(s.open) {
		t.Errorf("after marking: figures %v, stored %q", statsOf(page), s.favoritesOf("vera"))
	}
	// Marking twice (a second tab, a double click) changes nothing.
	s.as("vera").post(target, url.Values{"on": {"1"}})
	s.as("mona").post(target, url.Values{"on": {"1"}})
	// Everybody reads the number; only who is signed in gets the button.
	for _, name := range []string{"", "olga"} {
		body := s.page(name, entryURL(s.open, ""))
		if statsOf(body)["Favorites"] != "2" {
			t.Errorf("%q reads %q favourites, want 2", name, statsOf(body)["Favorites"])
		}
		if (tagWith(body, `id="favorite"`) != nil) != (name != "") {
			t.Errorf("%q: favourite button offered = %v", name, name == "")
		}
		if b := tagWith(body, `id="favorite-button"`); name != "" && b["aria-pressed"] != "false" {
			t.Errorf("%q sees somebody else's mark: %v", name, b)
		}
	}

	// HTMX gets the button alone, in its new state, and the number.
	rec = s.as("vera").post(target, url.Values{"on": {"0"}}, htmx...)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(body), `<form class="favorite" id="favorite"`) || strings.Contains(body, "<html") {
		t.Fatalf("HTMX answer = %d %s", rec.Code, body)
	}
	if b := tagWith(body, `id="favorite-button"`); b["aria-pressed"] != "false" || !strings.Contains(b["class"], "btn-icon") {
		t.Errorf("HTMX button = %v", b)
	}
	if !strings.Contains(body, `<dd class="num" id="favorite-count" hx-swap-oob="true">1</dd>`) {
		t.Errorf("HTMX answer does not update the number: %s", body)
	}
	if s.favoritesOf("vera") != "" || s.favoritesOf("mona") != num(s.open) {
		t.Errorf("stored: vera %q, mona %q", s.favoritesOf("vera"), s.favoritesOf("mona"))
	}
	// A button that carries its word keeps it.
	body = s.as("vera").post(target, url.Values{"on": {"1"}, "labelled": {"1"}}, htmx...).Body.String()
	if b := tagWith(body, `id="favorite-button"`); strings.Contains(b["class"], "btn-icon") || !strings.Contains(body, `<span>Favorite</span>`) || !strings.Contains(body, `name="labelled" value="1"`) {
		t.Errorf("labelled button = %s", body)
	}
}

// Without its single download the entry shows both buttons with words.
func TestKeepButtonsCarryWordsWithoutADownload(t *testing.T) {
	s := newShelf(t)
	page := entryArticle(s.page("vera", entryURL(s.open, ""))) // no files
	if b := tagWith(page, `id="favorite-button"`); strings.Contains(b["class"], "btn-icon") {
		t.Errorf("favourite button = %v, want words", b)
	}
	for _, want := range []string{`<span>Favorite</span>`, `<span>Add to collection</span>`, `<details class="collect collect-labelled">`} {
		if !strings.Contains(page, want) {
			t.Errorf("entry without files lacks %q", want)
		}
	}
	// Beside the download they are icons that keep their names.
	games := int64(1)
	withFile := entryWithFile(t, s.as("ulli"), s.srv, games, "Castle", "public", "publish", true, "castle.txt", "walls")
	page = entryArticle(s.page("vera", entryURL(withFile.entry, "")))
	if b := tagWith(page, `id="favorite-button"`); !strings.Contains(b["class"], "btn-icon") {
		t.Errorf("favourite button beside the download = %v", b)
	}
	for _, want := range []string{`<span class="visually-hidden">Favorite</span>`, `<span class="visually-hidden">Add to collection</span>`, `<details class="collect">`, `<div class="download-row">`} {
		if !strings.Contains(page, want) {
			t.Errorf("entry with a download lacks %q", want)
		}
	}
	if len(primaryButtons(page)) != 1 {
		t.Errorf("primary buttons = %v, want the download alone", primaryButtons(page))
	}
}

// Only entries one may open can be marked; taking a mark away always works.
func TestFavoriteRights(t *testing.T) {
	s := newShelf(t)
	mark := func(name string, entryID int64, on string, headers ...string) int {
		return s.as(name).post(entryURL(entryID, "favorite"), url.Values{"on": {on}}, headers...).Code
	}
	cases := []struct {
		name  string
		entry int64
		want  int
	}{
		{"vera", s.open, http.StatusSeeOther},
		{"vera", s.link, http.StatusSeeOther}, // she has the link
		{"vera", s.secret, http.StatusNotFound},
		{"vera", s.sketch, http.StatusNotFound},
		{"vera", 999, http.StatusNotFound},
		{"ulli", s.secret, http.StatusSeeOther}, // his own
		{"ulli", s.sketch, http.StatusSeeOther},
		{"mona", s.secret, http.StatusSeeOther}, // moderators see it
		{"", s.open, http.StatusUnauthorized},
	}
	for _, c := range cases {
		if got := mark(c.name, c.entry, "1"); got != c.want {
			t.Errorf("%q marks entry %d: %d, want %d", c.name, c.entry, got, c.want)
		}
	}
	if got := s.favoritesOf("vera"); got != num(s.open)+","+num(s.link) {
		t.Errorf("vera's favourites = %q", got)
	}
	if s.column(`SELECT COUNT(*) FROM favorites`) != "5" {
		t.Errorf("stored marks = %s, want 5", s.column(`SELECT COUNT(*) FROM favorites`))
	}
	// A visitor is sent to sign in by HTMX as well.
	rec := s.as("").post(entryURL(s.open, "favorite"), url.Values{"on": {"1"}}, htmx...)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("visitor with HTMX: %d %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	// No token, no change.
	if rec := s.as("vera").postRaw(entryURL(s.gold, "favorite"), url.Values{"on": {"1"}}); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF token: %d", rec.Code)
	}
	if strings.Contains(s.favoritesOf("vera"), num(s.gold)) {
		t.Error("a request without CSRF token marked an entry")
	}

	// The entry is hidden afterwards: the mark can still be taken away,
	// and the answer tells nothing about the entry.
	sqlExec(t, s.srv, `UPDATE entries SET visibility = 'private' WHERE id = ?`, s.link)
	rec = s.as("vera").post(entryURL(s.link, "favorite"), url.Values{"on": {"0"}}, htmx...)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "favorite-count") {
		t.Errorf("unmarking a hidden entry with HTMX: %d %s", rec.Code, rec.Body.String())
	}
	if got := s.favoritesOf("vera"); got != num(s.open) {
		t.Errorf("after unmarking the hidden entry: %q", got)
	}
}

// The favourites page lists what the member marked, the latest first, and
// only what they may still see.
func TestFavoritesPage(t *testing.T) {
	s := newShelf(t)
	for i, entryID := range []int64{s.open, s.link, s.gold} {
		if code := s.as("vera").post(entryURL(entryID, "favorite"), url.Values{"on": {"1"}}).Code; code != http.StatusSeeOther {
			t.Fatalf("mark %d: %d", entryID, code)
		}
		sqlExec(t, s.srv, `UPDATE favorites SET created_at = ? WHERE entry_id = ?`, 1000+i, entryID)
	}
	s.as("olga").post(entryURL(s.open, "favorite"), url.Values{"on": {"1"}})

	page := s.page("vera", "/favorites")
	if got := cardTitles(page); got != "Gold Farm,Hidden Gem,Iron Farm" {
		t.Errorf("vera's favourites = %q", got)
	}
	for _, want := range []string{
		"<h1>Favorites</h1>", `<span class="category-count num">3 entries</span>`,
		`href="` + entryURL(s.gold, "") + `"`, `<span class="badge">Unlisted</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("favourites page lacks %q", want)
		}
	}
	if strings.Contains(page, `class="panel empty"`) {
		t.Error("a filled favourites page shows the empty state")
	}
	// Everybody has their own list.
	if got := cardTitles(s.page("olga", "/favorites")); got != "Iron Farm" {
		t.Errorf("olga's favourites = %q", got)
	}
	if body := s.page("mona", "/favorites"); cardTitles(body) != "" || !strings.Contains(body, "<h2>No favorites yet</h2>") {
		t.Error("mona marked nothing and should get the empty state")
	}

	// What is hidden later leaves the list without a trace, and comes
	// back with the entry.
	sqlExec(t, s.srv, `UPDATE entries SET visibility = 'private' WHERE id = ?`, s.link)
	sqlExec(t, s.srv, `UPDATE entries SET status = 'draft' WHERE id = ?`, s.gold)
	page = s.page("vera", "/favorites")
	if got := cardTitles(page); got != "Iron Farm" || !strings.Contains(page, `<span class="category-count num">1 entry</span>`) {
		t.Errorf("after hiding two: %q", got)
	}
	sqlExec(t, s.srv, `UPDATE entries SET visibility = 'unlisted' WHERE id = ?`, s.link)
	if got := cardTitles(s.page("vera", "/favorites")); got != "Hidden Gem,Iron Farm" {
		t.Errorf("after showing one again: %q", got)
	}
	// Removing an entry removes the marks with it.
	if err := s.srv.entries.Delete(context.Background(), subjectOf(t, s.srv, "ulli"), s.open); err != nil {
		t.Fatal(err)
	}
	if got := s.favoritesOf("vera") + "|" + s.favoritesOf("olga"); got != num(s.link)+","+num(s.gold)+"|" {
		t.Errorf("marks after deleting the entry = %q", got)
	}
}

// ---- Collection menu of an entry page -----------------------------------------------

func TestCollectMenuStartsACollection(t *testing.T) {
	s := newShelf(t)
	page := entryArticle(s.page("vera", entryURL(s.open, "")))
	for _, want := range []string{
		`id="collect-menu"`, "You have no collections yet. Start one with this entry.",
		`<input type="hidden" name="entry" value="` + num(s.open) + `">`, `<label class="label" for="collect-name">New collection</label>`,
		`>Create collection</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("menu lacks %q", want)
		}
	}
	if strings.Contains(page, `<details class="collect collect-labelled" open`) {
		t.Error("the menu starts unfolded")
	}

	// Without scripts: back to the entry, with a word that it worked.
	rec := s.as("vera").post("/collections", url.Values{"name": {"  Watch   later "}, "entry": {num(s.open)}, "from": {"entry"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("create from the menu = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.follow("vera", rec)
	if toastOf(page) != "Collection created with this entry in it." {
		t.Errorf("message = %q", toastOf(page))
	}
	if s.names() != "vera/Watch later/0" || s.held(1) != num(s.open) {
		t.Errorf("stored: %q holding %q", s.names(), s.held(1))
	}
	item := tagWith(page, `id="collect-1"`)
	if item["aria-pressed"] != "true" || item["title"] != "Remove from Watch later" || !strings.Contains(page, `<span class="collect-name">Watch later</span>`) {
		t.Errorf("menu item = %v", item)
	}
	if strings.Contains(page, "You have no collections yet") {
		t.Error("the menu still says there are no collections")
	}

	// The same name again, with HTMX: the menu alone, with what is wrong.
	rec = s.as("vera").post("/collections", url.Values{"name": {"watch LATER"}, "entry": {num(s.gold)}, "from": {"entry"}}, htmx...)
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.HasPrefix(strings.TrimSpace(body), `<div class="menu collect-menu" id="collect-menu"`) {
		t.Fatalf("same name with HTMX = %d %s", rec.Code, body)
	}
	input := tagWith(body, `id="collect-name"`)
	if input["value"] != "watch LATER" || input["aria-invalid"] != "true" || input["aria-describedby"] != "collect-name-hint collect-name-error" {
		t.Errorf("refused name: input %v", input)
	}
	if !strings.Contains(body, ` required autocomplete="off" autofocus `) || !strings.Contains(body, `<span class="field-error" id="collect-name-error">You already have a collection with this name.</span>`) {
		t.Errorf("refused name: %s", body)
	}
	// It is the menu of the entry asked about: that one is not in the collection.
	if item := tagWith(body, `id="collect-1"`); item["aria-pressed"] != "false" || !strings.Contains(body, `name="entry" value="`+num(s.gold)+`"`) {
		t.Errorf("menu for the other entry: %v", item)
	}
	// Without scripts: the entry page again, menu unfolded.
	rec = s.as("vera").post("/collections", url.Values{"name": {""}, "entry": {num(s.gold)}, "from": {"entry"}})
	body = rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "<h1>Gold Farm</h1>") ||
		!strings.Contains(body, `<details class="collect collect-labelled" open>`) || !strings.Contains(body, "Give the collection a name.") {
		t.Errorf("empty name without scripts = %d", rec.Code)
	}
	if s.names() != "vera/Watch later/0" {
		t.Errorf("collections after refused names: %q", s.names())
	}

	// With HTMX and a good name: the menu, the new collection ticked.
	rec = s.as("vera").post("/collections", url.Values{"name": {"Farms"}, "entry": {num(s.gold)}, "from": {"entry"}}, htmx...)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "field-error") || tagWith(body, `id="collect-2"`)["aria-pressed"] != "true" || tagWith(body, `id="collect-name"`)["value"] != "" {
		t.Errorf("create with HTMX = %d %s", rec.Code, body)
	}
	if s.names() != "vera/Watch later/0,vera/Farms/0" || s.held(2) != num(s.gold) {
		t.Errorf("stored: %q holding %q", s.names(), s.held(2))
	}

	// An entry one may not see starts nothing.
	for _, hidden := range []int64{s.secret, s.sketch, 999} {
		if code := s.as("vera").post("/collections", url.Values{"name": {"Loot"}, "entry": {num(hidden)}, "from": {"entry"}}).Code; code != http.StatusNotFound {
			t.Errorf("collection around entry %d: %d, want 404", hidden, code)
		}
	}
	if strings.Contains(s.names(), "Loot") {
		t.Error("a refused entry left a collection behind")
	}
}

func TestCollectMenuSwitchesCollections(t *testing.T) {
	s := newShelf(t)
	later := s.collect("vera", "Later", false)
	shared := s.collect("vera", "Shared", true)
	target := collectionURL(later, "entries")
	form := func(entryID int64, in string) url.Values {
		return url.Values{"entry": {num(entryID)}, "in": {in}, "from": {"entry"}}
	}

	page := entryArticle(s.page("vera", entryURL(s.open, "")))
	itemForm := tagWith(page, `action="`+target+`"`)
	if itemForm["method"] != "post" || itemForm["hx-post"] != target || itemForm["hx-target"] != "#collect-menu" {
		t.Errorf("form of a collection in the menu = %v", itemForm)
	}
	if tagWith(page, `id="collect-`+num(later)+`"`)["aria-pressed"] != "false" || tagWith(page, `id="collect-`+num(shared)+`"`)["title"] != "Add to Shared" {
		t.Error("an entry in no collection should offer both")
	}

	// With HTMX: the menu in its new state.
	rec := s.as("vera").post(target, form(s.open, "1"), htmx...)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(body), `<div class="menu collect-menu" id="collect-menu"`) ||
		tagWith(body, `id="collect-`+num(later)+`"`)["aria-pressed"] != "true" || tagWith(body, `id="collect-`+num(shared)+`"`)["aria-pressed"] != "false" {
		t.Fatalf("adding with HTMX = %d %s", rec.Code, body)
	}
	// Twice is once.
	s.as("vera").post(target, form(s.open, "1"), htmx...)
	if s.held(later) != num(s.open) || s.held(shared) != "" {
		t.Errorf("held: later %q, shared %q", s.held(later), s.held(shared))
	}
	// Without scripts: back to the entry with a message.
	rec = s.as("vera").post(collectionURL(shared, "entries"), form(s.open, "1"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") || toastOf(s.follow("vera", rec)) != "Added to the collection." {
		t.Errorf("adding without scripts = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = s.as("vera").post(target, form(s.open, "0"))
	if rec.Code != http.StatusSeeOther || toastOf(s.follow("vera", rec)) != "Removed from the collection." {
		t.Errorf("removing without scripts = %d", rec.Code)
	}
	if s.held(later) != "" || s.held(shared) != num(s.open) {
		t.Errorf("held: later %q, shared %q", s.held(later), s.held(shared))
	}

	// Rights: one's own collections, and entries one may open.
	cases := []struct {
		name       string
		collection int64
		entry      int64
		want       int
	}{
		{"vera", later, s.link, http.StatusSeeOther},
		{"vera", later, s.secret, http.StatusNotFound},
		{"vera", later, s.sketch, http.StatusNotFound},
		{"vera", later, 999, http.StatusNotFound},
		{"vera", 999, s.open, http.StatusNotFound},
		{"olga", later, s.gold, http.StatusNotFound},   // private: as if it did not exist
		{"olga", shared, s.gold, http.StatusForbidden}, // public: visible, not hers
		{"mona", shared, s.gold, http.StatusForbidden}, // moderators do not fill other people's collections
		{adminName, later, s.gold, http.StatusNotFound},
		{"", shared, s.gold, http.StatusUnauthorized},
	}
	for _, c := range cases {
		if got := s.as(c.name).post(collectionURL(c.collection, "entries"), form(c.entry, "1")).Code; got != c.want {
			t.Errorf("%q puts entry %d into collection %d: %d, want %d", c.name, c.entry, c.collection, got, c.want)
		}
	}
	if code := s.as("olga").post(collectionURL(shared, "entries"), form(s.open, "0")).Code; code != http.StatusForbidden {
		t.Errorf("olga takes an entry out of vera's collection: %d", code)
	}
	if code := s.as("vera").postRaw(target, form(s.gold, "1")).Code; code != http.StatusForbidden {
		t.Errorf("without CSRF token: %d", code)
	}
	if s.held(later) != num(s.link) || s.held(shared) != num(s.open) {
		t.Errorf("after the refused requests: later %q, shared %q", s.held(later), s.held(shared))
	}
}

// A full collection says so where the member is looking.
func TestCollectMenuSaysWhenACollectionIsFull(t *testing.T) {
	s := newShelf(t)
	full := s.collect("vera", "Everything", false)
	sqlExec(t, s.srv, `WITH RECURSIVE n(i) AS (SELECT 1000 UNION ALL SELECT i + 1 FROM n WHERE i < 1000 + ? - 1)
		INSERT INTO entries (id, category_id, owner_id, title, visibility, status, created_at, updated_at, published_at)
		SELECT i, 1, 1, 'Filler ' || i, 'public', 'published', 1, 1, 1 FROM n`, collections.MaxEntries)
	sqlExec(t, s.srv, `INSERT INTO collection_entries (collection_id, entry_id, added_at) SELECT ?, id, 1 FROM entries WHERE id >= 1000`, full)
	form := url.Values{"entry": {num(s.open)}, "in": {"1"}, "from": {"entry"}}

	rec := s.as("vera").post(collectionURL(full, "entries"), form, htmx...)
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `<p class="field-error menu-problem" role="alert">This collection is full. Take something out first.</p>`) ||
		tagWith(body, `id="collect-`+num(full)+`"`)["aria-pressed"] != "false" {
		t.Errorf("full collection with HTMX = %d %s", rec.Code, body)
	}
	rec = s.as("vera").post(collectionURL(full, "entries"), form)
	// Without scripts the reason waits on the entry page, as a notice that stays.
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != entryURL(s.open, "") {
		t.Fatalf("full collection without scripts = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if page := s.follow("vera", rec); !strings.Contains(page, `role="alert"`) || !strings.Contains(page, `<p class="notice-title">This collection is full. Take something out first.</p>`) {
		t.Error("the entry page does not say that the collection is full")
	}
	if strings.Contains(","+s.held(full)+",", ","+num(s.open)+",") {
		t.Error("a full collection took another entry")
	}
}

// ---- Collections ------------------------------------------------------------------

func TestCollectionForm(t *testing.T) {
	s := newShelf(t)
	page := s.page("vera", "/collections/new")
	for _, want := range []string{
		"<h1>New collection</h1>", `<form class="form" method="post" action="/collections" hx-boost="true" hx-push-url="false" hx-disabled-elt=".actions .btn">`,
		`<label for="f-name">`, `maxlength="80"`, `<label for="f-description">`, `maxlength="500"`,
		`<input type="radio" name="public" value="0" checked>`, `<input type="radio" name="public" value="1">`,
		`<button class="btn btn-primary" type="submit">Create collection</button>`, `<a class="btn btn-secondary" href="/collections">Cancel</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("form lacks %q", want)
		}
	}

	// What is wrong is said at the field; what was typed stays.
	rec := s.as("vera").post("/collections", url.Values{"name": {" "}, "description": {strings.Repeat("x", 501)}, "public": {"1"}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty name = %d", rec.Code)
	}
	for _, want := range []string{
		`<span class="field-error" id="f-name-error">Give the collection a name.</span>`,
		`<span class="field-error" id="f-description-error">Keep the description to 500 characters.</span>`,
		`<input type="radio" name="public" value="1" checked>`, strings.Repeat("x", 501) + "</textarea>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("refused form lacks %q", want)
		}
	}
	if name := tagWith(body, `id="f-name"`); name["aria-invalid"] != "true" {
		t.Errorf("name input = %v", name)
	}
	if s.names() != "" {
		t.Errorf("a refused form stored %q", s.names())
	}

	rec = s.as("vera").post("/collections", url.Values{"name": {"Castle builds"}, "description": {"Walls, towers\r\nand gates."}, "public": {"1"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != collectionURL(1, "") {
		t.Fatalf("create = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.follow("vera", rec)
	for _, want := range []string{
		"<h1>Castle builds</h1>", `<span class="badge">Public</span>`, `<p class="collection-desc">Walls, towers
and gates.</p>`, "<h2>Nothing in this collection yet</h2>", `href="` + collectionURL(1, "edit") + `">Edit collection</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("new collection lacks %q", want)
		}
	}
	if toastOf(page) != "Collection created." || s.names() != "vera/Castle builds/1" {
		t.Errorf("message %q, stored %q", toastOf(page), s.names())
	}
	// The same name again is refused; somebody else may use it.
	if code := s.as("vera").post("/collections", url.Values{"name": {"castle BUILDS"}}).Code; code != http.StatusUnprocessableEntity {
		t.Errorf("same name = %d", code)
	}
	if code := s.as("olga").post("/collections", url.Values{"name": {"Castle builds"}}).Code; code != http.StatusSeeOther {
		t.Errorf("same name by another member = %d", code)
	}
	// Markup in a name or description is text.
	s.as("olga").post("/collections", url.Values{"name": {`<b>bold</b>`}, "description": {`<script>alert(1)</script>`}, "public": {"1"}})
	page = s.page("", collectionURL(3, ""))
	if strings.Contains(page, "<b>bold</b>") || strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "&lt;b&gt;bold&lt;/b&gt;") {
		t.Error("a collection page shows typed markup as markup")
	}
	// No token, no collection; no account, no form.
	if code := s.as("vera").postRaw("/collections", url.Values{"name": {"Sneaky"}}).Code; code != http.StatusForbidden {
		t.Errorf("without CSRF token: %d", code)
	}
	if code := s.as("").post("/collections", url.Values{"name": {"Sneaky"}}).Code; code != http.StatusUnauthorized {
		t.Errorf("visitor creates a collection: %d", code)
	}
	if strings.Contains(s.names(), "Sneaky") {
		t.Error("a refused request stored a collection")
	}
}

// The own collections, the one changed last first, each with how it is
// shared and what it holds.
func TestCollectionsPageListsTheOwn(t *testing.T) {
	s := newShelf(t)
	s.collect("vera", "Later", false, s.open, s.gold)
	s.collect("vera", "Shared", true)
	s.collect("olga", "Olga's", true, s.open)
	sqlExec(t, s.srv, `UPDATE collections SET updated_at = id, description = 'For a rainy day.' WHERE name = 'Later'`)
	sqlExec(t, s.srv, `UPDATE collections SET updated_at = 50 WHERE name = 'Shared'`)

	page := s.page("vera", "/collections")
	row := regexp.MustCompile(`(?s)<a class="row-link" href="([^"]+)">(.*?)</a>`)
	var rows []string
	for _, m := range row.FindAllStringSubmatch(page, -1) {
		rows = append(rows, m[1]+" "+strings.Join(strings.Fields(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(m[2], " ")), " "))
	}
	want := []string{"/collections/2 Shared Public 0 entries", "/collections/1 Later Private For a rainy day. 2 entries"}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Errorf("rows = %q, want %q", rows, want)
	}
	if !strings.Contains(page, `<a class="btn btn-primary" href="/collections/new">New collection</a>`) || strings.Contains(page, `class="panel empty"`) {
		t.Error("a filled page should offer a new collection and no empty state")
	}
	if strings.Contains(page, "Olga") {
		t.Error("the page lists somebody else's collection")
	}
}

// Who sees a collection, and which of its entries.
func TestCollectionPageByReader(t *testing.T) {
	s := newShelf(t)
	shared := s.collect("vera", "Shared", true, s.open, s.link, s.secret, s.sketch, s.gold)
	private := s.collect("vera", "Mine", false, s.open)
	cases := []struct {
		name   string
		titles string
		count  string
	}{
		{"", "Gold Farm,Iron Farm", "2 entries"},
		{"olga", "Gold Farm,Iron Farm", "2 entries"},
		{"vera", "Gold Farm,Hidden Gem,Iron Farm", "3 entries"},                    // the owner keeps what the link reaches
		{"ulli", "Gold Farm,Sketch,Secret Base,Hidden Gem,Iron Farm", "5 entries"}, // his own entries
		{"mona", "Gold Farm,Iron Farm", "2 entries"},                               // staff read like members (D-48)
	}
	for _, c := range cases {
		page := s.page(c.name, collectionURL(shared, ""))
		if got := cardTitles(page); got != c.titles || !strings.Contains(page, "<span>"+c.count+"</span>") {
			t.Errorf("%q is shown %q, want %q (%s)", c.name, got, c.titles, c.count)
		}
		own := c.name == "vera"
		if strings.Contains(page, "Edit collection") != own || strings.Contains(page, `<span class="badge">Public</span>`) != own {
			t.Errorf("%q: owner controls shown = %v", c.name, !own)
		}
		if strings.Contains(page, `>Delete collection</button>`) != (c.name == "mona") {
			t.Errorf("%q: delete offered wrongly", c.name)
		}
		// The owner comes from their collections, everybody else from the profile.
		crumb := `<a href="/u/vera?tab=collections">vera</a>`
		if own {
			crumb = `<a href="/collections">Collections</a>`
		}
		if !strings.Contains(page, crumb) {
			t.Errorf("%q: breadcrumb lacks %s", c.name, crumb)
		}
	}
	// What is marked on a card: only what is not public for everybody.
	page := s.page("vera", collectionURL(shared, ""))
	if strings.Count(page, `<span class="badge">Unlisted</span>`) != 1 || strings.Contains(page, "badge-dashed") {
		t.Error("the owner's view should mark the unlisted entry and nothing else")
	}

	// A private collection exists for its owner alone.
	for name, want := range map[string]int{"vera": http.StatusOK, "olga": http.StatusNotFound, "mona": http.StatusNotFound, adminName: http.StatusNotFound, "": http.StatusNotFound} {
		for _, action := range []string{"", "edit"} {
			wanted := want
			if name == "" && action == "edit" {
				wanted = http.StatusSeeOther // asked to sign in before anything is looked up
			}
			if got := s.as(name).get(collectionURL(private, action)).Code; got != wanted {
				t.Errorf("%q opens the private collection (%q): %d, want %d", name, action, got, wanted)
			}
		}
	}
	if rec := s.as("vera").get(collectionURL(private, "")); !strings.Contains(rec.Header().Get("X-Robots-Tag"), "noindex") || !strings.Contains(rec.Body.String(), `<span class="badge badge-dark">Private</span>`) {
		t.Error("a private collection should be marked and kept out of search engines")
	}
	if code := s.as("vera").get(collectionURL(999, "")).Code; code != http.StatusNotFound {
		t.Errorf("missing collection = %d", code)
	}
}

func TestCollectionEdit(t *testing.T) {
	s := newShelf(t)
	id := s.collect("vera", "Shared", true, s.open, s.gold, s.secret)
	edit := collectionURL(id, "edit")

	page := s.page("vera", edit)
	for _, want := range []string{
		"<h1>Edit collection</h1>", `action="` + collectionURL(id, "") + `"`, `value="Shared"`,
		`<input type="radio" name="public" value="1" checked>`, `Entries <span class="count">2</span>`,
		">Iron Farm</span>", ">Gold Farm</span>", `Remove<span class="visually-hidden"> Gold Farm</span>`,
		`action="` + collectionURL(id, "delete") + `"`, `<input type="checkbox" name="confirm" value="yes" required>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if strings.Contains(page, "Secret Base") {
		t.Error("the edit page names an entry its owner hid")
	}
	// Changing is the owner's alone, moderators and admins included.
	for name, want := range map[string]int{"olga": http.StatusForbidden, "mona": http.StatusForbidden, adminName: http.StatusForbidden, "": http.StatusSeeOther} {
		if got := s.as(name).get(edit).Code; got != want {
			t.Errorf("%q opens the edit page: %d, want %d", name, got, want)
		}
		wantPost := want
		if name == "" {
			wantPost = http.StatusUnauthorized
		}
		if got := s.as(name).post(collectionURL(id, ""), url.Values{"name": {"Taken over"}}).Code; got != wantPost {
			t.Errorf("%q saves the collection: %d, want %d", name, got, wantPost)
		}
	}
	if code := s.as("vera").postRaw(collectionURL(id, ""), url.Values{"name": {"Taken over"}}).Code; code != http.StatusForbidden {
		t.Errorf("without CSRF token: %d", code)
	}
	if s.names() != "vera/Shared/1" {
		t.Errorf("after refused changes: %q", s.names())
	}

	// A refused change shows the form again; the page still names the collection as stored.
	rec := s.as("vera").post(collectionURL(id, ""), url.Values{"name": {""}, "description": {"New words"}, "public": {"0"}})
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "Give the collection a name.") || !strings.Contains(body, "New words</textarea>") ||
		!strings.Contains(body, `<a href="`+collectionURL(id, "")+`">Shared</a>`) || !strings.Contains(body, `<input type="radio" name="public" value="0" checked>`) {
		t.Errorf("refused change = %d", rec.Code)
	}
	rec = s.as("vera").post(collectionURL(id, ""), url.Values{"name": {"Mine now"}, "description": {"New words"}, "public": {"0"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != collectionURL(id, "") || toastOf(s.follow("vera", rec)) != "Collection saved." {
		t.Errorf("save = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if s.names() != "vera/Mine now/0" || s.as("olga").get(collectionURL(id, "")).Code != http.StatusNotFound {
		t.Errorf("after making it private: %q, still open to others", s.names())
	}

	// Taking an entry out from the list of the edit page.
	rec = s.as("vera").post(collectionURL(id, "entries"), url.Values{"entry": {num(s.gold)}, "in": {"0"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != edit+"#entries" {
		t.Fatalf("remove = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	page = s.page("vera", edit)
	if toastOf(page) != "Removed from the collection." || strings.Contains(page, "Gold Farm") || !strings.Contains(page, `Entries <span class="count">1</span>`) {
		t.Errorf("after removing: message %q", toastOf(page))
	}
	// What the owner can no longer see can still be taken out by number.
	if code := s.as("vera").post(collectionURL(id, "entries"), url.Values{"entry": {num(s.secret)}, "in": {"0"}}).Code; code != http.StatusSeeOther || s.held(id) != num(s.open) {
		t.Errorf("removing a hidden entry: %d, held %q", code, s.held(id))
	}
}

func TestCollectionDelete(t *testing.T) {
	s := newShelf(t)
	shared := s.collect("vera", "Shared", true, s.open)
	private := s.collect("vera", "Mine", false, s.open)
	other := s.collect("vera", "Other", true)
	confirm := url.Values{"confirm": {"yes"}}

	// Not without the tick: back to where the form is.
	rec := s.as("vera").post(collectionURL(shared, "delete"), url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != collectionURL(shared, "edit") ||
		!strings.Contains(s.follow("vera", rec), "Tick the box to confirm that the collection should be deleted.") {
		t.Errorf("unconfirmed delete by the owner = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = s.as("mona").post(collectionURL(shared, "delete"), url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != collectionURL(shared, "") {
		t.Errorf("unconfirmed delete by a moderator = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(s.follow("mona", rec), "Tick the box to confirm that the collection should be deleted.") {
		t.Error("the unconfirmed delete is not explained")
	}
	cases := []struct {
		name       string
		collection int64
		want       int
	}{
		{"olga", shared, http.StatusForbidden},
		{"", shared, http.StatusUnauthorized},
		{"olga", private, http.StatusNotFound},
		{"mona", private, http.StatusNotFound}, // moderators only remove what they can see
		{adminName, private, http.StatusNotFound},
		{"vera", 999, http.StatusNotFound},
	}
	for _, c := range cases {
		if got := s.as(c.name).post(collectionURL(c.collection, "delete"), confirm).Code; got != c.want {
			t.Errorf("%q deletes collection %d: %d, want %d", c.name, c.collection, got, c.want)
		}
	}
	if code := s.as("vera").postRaw(collectionURL(shared, "delete"), confirm).Code; code != http.StatusForbidden {
		t.Errorf("without CSRF token: %d", code)
	}
	if s.names() != "vera/Shared/1,vera/Mine/0,vera/Other/1" {
		t.Fatalf("after refused deletes: %q", s.names())
	}

	// The owner ends up on their collections, a moderator on the profile.
	rec = s.as("vera").post(collectionURL(private, "delete"), confirm)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/collections" || toastOf(s.follow("vera", rec)) != "Collection deleted." {
		t.Errorf("delete by the owner = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = s.as("mona").post(collectionURL(shared, "delete"), confirm)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/u/vera?tab=collections" || toastOf(s.follow("mona", rec)) != "Collection deleted." {
		t.Errorf("delete by a moderator = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = s.as(adminName).post(collectionURL(other, "delete"), confirm)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("delete by the admin = %d", rec.Code)
	}
	if s.names() != "" || s.held(shared) != "" {
		t.Errorf("left: %q, entries %q", s.names(), s.held(shared))
	}
	// The entries are untouched.
	if s.as("").get(entryURL(s.open, "")).Code != http.StatusOK {
		t.Error("deleting a collection took an entry with it")
	}
}

// A profile lists what its member shares, with the number each reader
// gets to see.
func TestProfileListsPublicCollections(t *testing.T) {
	s := newShelf(t)
	shared := s.collect("vera", "Shared", true, s.open, s.link, s.secret)
	s.collect("vera", "Mine", false, s.open)
	tab := "/u/vera?tab=collections"
	for name, count := range map[string]string{"": "1 entry", "olga": "1 entry", "vera": "2 entries", "mona": "1 entry"} {
		page := s.page(name, tab)
		if !strings.Contains(page, `<a class="row-link" href="`+collectionURL(shared, "")+`">`) || !strings.Contains(page, `<span class="row-link-count">`+count+`</span>`) {
			t.Errorf("%q: the tab lacks the shared collection with %q", name, count)
		}
		if strings.Contains(page, "Mine") || strings.Contains(page, `class="panel empty"`) {
			t.Errorf("%q: the tab shows the private collection or an empty state", name)
		}
		// How it is shared is said on the member's own pages, not here.
		if strings.Contains(page, `<span class="badge">Public</span>`) {
			t.Errorf("%q: the profile marks its collections as public", name)
		}
	}
	// Nothing shared: the empty state stays.
	if page := s.page("", "/u/olga?tab=collections"); !strings.Contains(page, "<h2>No public collections</h2>") {
		t.Error("a member without public collections should get the empty state")
	}
}

// Removing an entry takes it out of every collection.
func TestCollectionsLoseDeletedEntries(t *testing.T) {
	s := newShelf(t)
	id := s.collect("vera", "Shared", true, s.open, s.gold)
	if err := s.srv.entries.Delete(context.Background(), subjectOf(t, s.srv, "ulli"), s.open); err != nil {
		t.Fatal(err)
	}
	if s.held(id) != num(s.gold) {
		t.Errorf("after deleting an entry the collection holds %q", s.held(id))
	}
	if got := cardTitles(s.page("", collectionURL(id, ""))); got != "Gold Farm" {
		t.Errorf("collection page = %q", got)
	}
}
