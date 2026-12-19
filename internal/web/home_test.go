package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/visits"
)

// sqlExec runs a statement for things that get proper actions in later
// tasks (verifying, pinning) or that stand for many visits.
func sqlExec(t *testing.T, srv *Server, query string, args ...any) {
	t.Helper()
	if _, err := srv.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// cardTitles lists the titles of the cards of a page in their order.
func cardTitles(body string) string {
	var titles []string
	for _, m := range regexp.MustCompile(`<span class="card-title">([^<]*)</span>`).FindAllStringSubmatch(body, -1) {
		titles = append(titles, m[1])
	}
	return strings.Join(titles, ",")
}

func viewsOf(t *testing.T, srv *Server, id int64) (views, days int) {
	t.Helper()
	if err := srv.db.QueryRow("SELECT views FROM entries WHERE id = ?", id).Scan(&views); err != nil {
		t.Fatal(err)
	}
	if err := srv.db.QueryRow("SELECT COALESCE(SUM(views), 0) FROM entry_daily_stats WHERE entry_id = ?", id).Scan(&days); err != nil {
		t.Fatal(err)
	}
	return views, days
}

func TestHomeCategoryViewer(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	farms := addCategory(t, srv, minecraft, "Farms", store.CategoryInherit)
	addCategory(t, srv, minecraft, "Redstone", store.CategoryInherit)
	factorio := addCategory(t, srv, games, "Factorio", store.CategoryInherit)
	media := addCategory(t, srv, 0, "Media", store.CategoryInherit)
	addCategory(t, srv, 0, "Software", store.CategoryInherit)
	addEntry(t, srv, "ulli", games, "Loose", store.EntryPublic, true)
	addEntry(t, srv, "ulli", minecraft, "Castle", store.EntryPublic, true)
	addEntry(t, srv, "ulli", farms, "Iron farm", store.EntryPublic, true)
	addEntry(t, srv, "ulli", farms, "Ulli's draft", store.EntryPublic, false)
	addEntry(t, srv, "ulli", factorio, "Main bus", store.EntryPublic, true)
	addEntry(t, srv, "ulli", media, "Mix", store.EntryPublic, true)

	vera := signedIn(t, srv, "vera")
	rec := vera.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("home = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		// the list of top-level categories with what they hold
		`href="/" hx-get="/" aria-current="location"`,
		`<span class="viewer-root-name">Games</span>`,
		`<span class="viewer-root-count num">4</span>`,
		`href="/?c=media" hx-get="/?c=media"`,
		`href="/?c=software" hx-get="/?c=software"`,
		// the opened category
		`<h2>Games</h2>`,
		`href="/c/games"`,
		`View all <span class="num">4</span>`,
		`href="/random?in=games" rel="nofollow"`,
		"Roll the dice",
		// its subcategories
		`href="/c/games/minecraft"`,
		`2 entries · Farms, Redstone`,
		`href="/c/games/factorio"`,
		`<span class="viewer-sub-summary num">1 entry</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	if strings.Count(body, `aria-current="location"`) != 1 {
		t.Error("exactly one top-level category should be marked as open")
	}

	// The owner finds their draft counted, like on the category page.
	if body := signedIn(t, srv, "ulli").get("/").Body.String(); !strings.Contains(body, `View all <span class="num">5</span>`) || !strings.Contains(body, `3 entries · Farms, Redstone`) {
		t.Error("the owner's draft is not counted for them")
	}

	// Another category is opened through the address.
	body = vera.get("/?c=media").Body.String()
	for _, want := range []string{
		`href="/?c=media" hx-get="/?c=media" aria-current="location"`, `<h2>Media</h2>`, `href="/random?in=media"`,
		// without subcategories the category itself is the one row
		`href="/c/media"`, "All entries", `<span class="viewer-sub-summary num">1 entry</span>`,
		// the first category needs no parameter; the featured switch keeps the open category
		`href="/" hx-get="/"`, `href="/?c=media&amp;sort=trending"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home with Media open lacks %q", want)
		}
	}
	// Nothing to pick from: no dice.
	body = vera.get("/?c=software").Body.String()
	if !strings.Contains(body, `<h2>Software</h2>`) || !strings.Contains(body, `View all <span class="num">0</span>`) || strings.Contains(body, "Roll the dice") {
		t.Error("an empty category should be shown without the dice")
	}
	// An unknown name opens the first category.
	if body := vera.get("/?c=nothing").Body.String(); !strings.Contains(body, `<h2>Games</h2>`) || strings.Contains(body, "nothing") {
		t.Error("an unknown category name should fall back to the first category")
	}
}

func TestHomeFeatured(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	staff := addCategory(t, srv, 0, "Staff", store.CategoryRoles, store.RoleModerator)
	seen := addEntry(t, srv, "ulli", minecraft, "Seen", store.EntryPublic, true)
	loaded := addEntry(t, srv, "ulli", games, "Loaded", store.EntryPublic, true)
	checked := addEntry(t, srv, "olga", games, "Checked", store.EntryPublic, true)
	addEntry(t, srv, "ulli", games, "Quiet", store.EntryPublic, true)
	addEntry(t, srv, "ulli", games, "Draft", store.EntryPublic, false)
	addEntry(t, srv, "ulli", games, "Private", store.EntryPrivate, true)
	addEntry(t, srv, "ulli", games, "Unlisted", store.EntryUnlisted, true)
	addEntry(t, srv, "mona", staff, "Internal", store.EntryPublic, true)
	sqlExec(t, srv, "UPDATE entries SET views = 1234 WHERE id = ?", seen)
	sqlExec(t, srv, "UPDATE entries SET views = 1, downloads = 500 WHERE id = ?", loaded)
	sqlExec(t, srv, "UPDATE entries SET views = 900, verified_at = 1 WHERE id = ?", checked)
	sqlExec(t, srv, "INSERT INTO entry_daily_stats (entry_id, day, views) VALUES (?, strftime('%Y-%m-%d', 'now'), 40)", loaded)

	vera, ulli := signedIn(t, srv, "vera"), signedIn(t, srv, "ulli")
	body := vera.get("/").Body.String()
	// Loaded: 1 + 3×500 = 1501; Checked: 900 × 1.5 = 1350; Seen: 1234.
	if got := cardTitles(body); got != "Loaded,Checked,Seen,Quiet" {
		t.Errorf("popular = %q", got)
	}
	for _, want := range []string{
		`<h2 id="featured-h">Featured</h2>`,
		`href="/" hx-get="/" aria-current="page"`,
		`href="/?sort=trending" hx-get="/?sort=trending"`,
		`<span class="card-where">Minecraft</span>`,
		`<span class="num">1.2k views</span>`,
		`<span class="num">1 view</span>`,
		"Verified",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("featured lacks %q", want)
		}
	}
	if strings.Contains(body, "card-hero") || strings.Contains(body, "Pinned") || strings.Count(body, "badge-verified") != 1 {
		t.Error("without a pin there is no large card; one entry is verified")
	}
	// What the owner alone can see is not put forward, not even for them.
	if got := cardTitles(ulli.get("/").Body.String()); got != "Loaded,Checked,Seen,Quiet" {
		t.Errorf("popular for the owner = %q", got)
	}
	// Whoever may see the restricted category gets its entries too.
	if got := cardTitles(signedIn(t, srv, "mona").get("/").Body.String()); got != "Loaded,Checked,Seen,Internal,Quiet" {
		t.Errorf("popular for a moderator = %q", got)
	}

	// Trending: this week's visits first.
	body = vera.get("/?sort=trending").Body.String()
	if got := cardTitles(body); got != "Loaded,Checked,Seen,Quiet" {
		t.Errorf("trending = %q", got)
	}
	sqlExec(t, srv, "INSERT INTO entry_daily_stats (entry_id, day, views) VALUES (?, strftime('%Y-%m-%d', 'now'), 90)", seen)
	body = vera.get("/?sort=trending").Body.String()
	if got := cardTitles(body); got != "Seen,Loaded,Checked,Quiet" {
		t.Errorf("trending after a busy day = %q", got)
	}
	if !strings.Contains(body, `href="/?sort=trending" hx-get="/?sort=trending" aria-current="page"`) || strings.Count(body, `aria-current="page"`) != 1 {
		t.Error("the Trending segment is not the marked one")
	}

	// A pinned entry leads as the large card, with both numbers and where it is filed.
	sqlExec(t, srv, "UPDATE entries SET pinned_at = 5 WHERE id = ?", seen)
	body = vera.get("/").Body.String()
	if got := cardTitles(body); got != "Seen,Loaded,Checked,Quiet" {
		t.Errorf("with a pin = %q", got)
	}
	hero := body[strings.Index(body, `class="card card-hero"`):]
	hero = hero[:strings.Index(hero, "</a>")]
	for _, want := range []string{`href="/e/` + fmt.Sprint(seen) + `"`, "Pinned", "Minecraft · Games · ulli", "1.2k", `<span class="visually-hidden">views</span>`, `<span class="visually-hidden">downloads</span>`} {
		if !strings.Contains(hero, want) {
			t.Errorf("large card lacks %q", want)
		}
	}
	if strings.Count(body, "card-hero") != 1 || !strings.Contains(body, `class="featured-beside"`) {
		t.Error("the pinned entry should be the one large card, with cards beside it")
	}
}

func TestHomeLoadsMoreFeaturedEntries(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	for i := 1; i <= 19; i++ {
		id := addEntry(t, srv, "ulli", games, fmt.Sprintf("Entry %02d", i), store.EntryPublic, true)
		sqlExec(t, srv, "UPDATE entries SET views = ? WHERE id = ?", 100-i, id)
	}
	vera := signedIn(t, srv, "vera")
	count := func(target string) (cards int, more string) {
		body := vera.get(target).Body.String()
		if m := regexp.MustCompile(`id="featured-more" href="([^"]*)" hx-get="([^"]*)"`).FindStringSubmatch(body); m != nil {
			if m[1] != m[2] {
				t.Errorf("%s: Load more leads to %q without and %q with HTMX", target, m[1], m[2])
			}
			more = strings.ReplaceAll(m[1], "&amp;", "&")
		}
		return strings.Count(body, `class="card"`), more
	}
	for _, step := range []struct {
		target string
		cards  int
		more   string
	}{
		{"/", 8, "/?more=1"},
		{"/?more=1", 16, "/?more=2"},
		{"/?more=2", 19, ""},
		{"/?more=999", 19, ""},
		{"/?more=-3", 8, "/?more=1"},
		{"/?more=x", 8, "/?more=1"},
		{"/?sort=trending&more=1", 16, "/?more=2&sort=trending"},
	} {
		if cards, more := count(step.target); cards != step.cards || more != step.more {
			t.Errorf("%s: %d cards, more %q; want %d, %q", step.target, cards, more, step.cards, step.more)
		}
	}
	// Switching the order starts with the first batch again.
	if body := vera.get("/?more=1").Body.String(); !strings.Contains(body, `href="/?sort=trending" hx-get="/?sort=trending"`) {
		t.Error("the order switch should not carry the number of batches along")
	}
	// The pinned entry comes on top of the batch.
	sqlExec(t, srv, "UPDATE entries SET pinned_at = 1 WHERE title = 'Entry 19'")
	if cards, more := count("/"); cards != 8 || more != "/?more=1" {
		t.Errorf("with a pin: %d cards, more %q", cards, more)
	}
	if got := cardTitles(vera.get("/").Body.String()); !strings.HasPrefix(got, "Entry 19,Entry 01,") {
		t.Errorf("with a pin: %q", got)
	}
}

func TestHomeForVisitorsAndEmptyStates(t *testing.T) {
	// A private instance shows visitors nothing.
	private := newTestServer(t)
	if rec := newClient(t, private.Handler()).get("/"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("private instance, visitor: %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	// No categories yet: the admin is shown the way, everyone else is told.
	cast(t, private)
	if body := adminClient(t, private).get("/").Body.String(); !strings.Contains(body, "No categories yet") || !strings.Contains(body, `href="/settings/categories">Create category</a>`) || strings.Contains(body, "Featured") {
		t.Error("admin without categories: expected the way to create one")
	}
	if body := signedIn(t, private, "vera").get("/").Body.String(); !strings.Contains(body, "No categories yet") || strings.Contains(body, "Create category") {
		t.Error("viewer without categories: expected an explanation without a button")
	}

	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	members := addCategory(t, srv, 0, "Members", store.CategoryMembers)
	// Categories, but nothing published: uploaders are offered to start.
	for name, offered := range map[string]bool{"vera": false, "ulli": true} {
		body := signedIn(t, srv, name).get("/").Body.String()
		if !strings.Contains(body, "No entries yet") || strings.Contains(body, `id="featured-popular"`) {
			t.Errorf("%s: expected the empty state without the order switch", name)
		}
		if got := strings.Contains(body, `href="/entries/new">Upload entry</a>`); got != offered {
			t.Errorf("%s: Upload entry offered = %v, want %v", name, got, offered)
		}
	}
	addEntry(t, srv, "ulli", games, "For all", store.EntryPublic, true)
	addEntry(t, srv, "ulli", members, "For members", store.EntryPublic, true)
	visitor := newClient(t, srv.Handler())
	rec := visitor.get("/")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || cardTitles(body) != "For all" || strings.Contains(body, "Members") || strings.Contains(body, "Upload entry") {
		t.Errorf("public instance, visitor: status %d, cards %q", rec.Code, cardTitles(body))
	}
	if got := cardTitles(signedIn(t, srv, "vera").get("/").Body.String()); got != "For members,For all" {
		t.Errorf("member: cards %q", got)
	}
}

func TestHomeWorksWithoutScriptAndLoadsNothingForeign(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addCategory(t, srv, 0, "Media", store.CategoryInherit)
	ulli := signedIn(t, srv, "ulli")
	with := entryWithPictures(t, ulli, srv, games, "With cover", "public", "publish", finishedPicture(t, ulli, "cover.jpg", jpegPicture(t, 800, 500, 1)))
	addEntry(t, srv, "ulli", games, "Without", store.EntryPublic, true)
	sqlExec(t, srv, "UPDATE entries SET pinned_at = 1 WHERE id = ?", with)

	body := signedIn(t, srv, "vera").get("/").Body.String()
	// Every HTMX request has a plain link to the same address.
	pairs := regexp.MustCompile(`href="([^"]*)"[^>]*?hx-get="([^"]*)"`).FindAllStringSubmatch(body, -1)
	if len(pairs) < 4 {
		t.Fatalf("expected the category list and the order switch as links, found %d", len(pairs))
	}
	for _, pair := range pairs {
		if pair[1] != pair[2] {
			t.Errorf("link to %q asks HTMX for %q", pair[1], pair[2])
		}
	}
	if strings.Count(body, "hx-get=") != len(pairs) {
		t.Error("an HTMX request without a plain link")
	}
	if m := regexp.MustCompile(`(?i)(src|href|srcset)="(https?:)?//[^"]*"`).FindString(body); m != "" {
		t.Errorf("external resource referenced: %s", m)
	}
	if inlineStyle.MatchString(body) || inlineEvent.MatchString(body) {
		t.Error("inline style or event handler")
	}
	// The cover comes from this server, in both formats, and is decoration.
	picture := fmt.Sprintf("/e/%d/images/%d/", with, pictureIDs(t, srv, with)[0])
	for _, want := range []string{`type="image/avif" srcset="` + picture, `type="image/webp" srcset="` + picture, `src="` + picture + `card-640.webp" alt=""`} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	// The row of the category shows the cover as a small picture.
	if !strings.Contains(body, `class="viewer-thumb"`) {
		t.Error("the category row shows no cover")
	}
}

func TestRollTheDice(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	addCategory(t, srv, 0, "Empty", store.CategoryInherit)
	staff := addCategory(t, srv, 0, "Staff", store.CategoryRoles, store.RoleModerator)
	a := addEntry(t, srv, "ulli", games, "A", store.EntryPublic, true)
	b := addEntry(t, srv, "ulli", minecraft, "B", store.EntryPublic, true)
	addEntry(t, srv, "ulli", minecraft, "Draft", store.EntryPublic, false)
	addEntry(t, srv, "mona", staff, "Internal", store.EntryPublic, true)

	vera := signedIn(t, srv, "vera")
	seen := map[string]bool{}
	for range 40 {
		rec := vera.get("/random?in=games")
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("roll = %d", rec.Code)
		}
		seen[rec.Header().Get("Location")] = true
	}
	if len(seen) != 2 || !seen[entryURL(a, "")] || !seen[entryURL(b, "")] {
		t.Errorf("rolled %v, want the two published entries", seen)
	}
	if rec := vera.get("/random?in=games/minecraft"); rec.Header().Get("Location") != entryURL(b, "") || rec.Header().Get("X-Robots-Tag") == "" {
		t.Errorf("roll in Minecraft → %q (robots %q)", rec.Header().Get("Location"), rec.Header().Get("X-Robots-Tag"))
	}
	// Nothing to pick from: back to the category, with a word about it.
	rec := vera.get("/random?in=empty")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/c/empty" {
		t.Errorf("roll in an empty category = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if body := vera.get("/c/empty").Body.String(); !strings.Contains(body, "There are no entries to pick from here yet.") {
		t.Error("no word about the empty category")
	}
	// A hidden category is like a missing one.
	for _, target := range []string{"/random?in=staff", "/random?in=nothing", "/random"} {
		if rec := vera.get(target); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", target, rec.Code)
		}
	}
	if rec := signedIn(t, srv, "mona").get("/random?in=staff"); rec.Code != http.StatusSeeOther {
		t.Errorf("moderator rolls in Staff = %d", rec.Code)
	}
	if rec := newClient(t, srv.Handler()).get("/random?in=games"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("visitor on a private instance = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestEntryPageCountsViews(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	id := addEntry(t, srv, "ulli", games, "Farm", store.EntryPublic, true)
	unlisted := addEntry(t, srv, "ulli", games, "By link", store.EntryUnlisted, true)
	draft := addEntry(t, srv, "ulli", games, "Draft", store.EntryPublic, false)
	page := entryURL(id, "")

	steps := []struct {
		name    string
		visit   func() int
		counted int
	}{
		{"a member", func() int { return signedIn(t, srv, "vera").get(page).Code }, 1},
		{"a visitor", func() int { return newClient(t, srv.Handler()).get(page).Code }, 2},
		{"the owner", func() int { return signedIn(t, srv, "ulli").get(page).Code }, 2},
		// Olga has not been counted yet, so only the purpose keeps these out.
		{"a browser fetching ahead", func() int { return signedIn(t, srv, "olga").get(page, "Sec-Purpose", "prefetch;prerender").Code }, 2},
		{"an older browser fetching ahead", func() int { return signedIn(t, srv, "olga").get(page, "Purpose", "prefetch").Code }, 2},
		{"staff", func() int { return signedIn(t, srv, "mona").get(page).Code }, 3},
	}
	for _, step := range steps {
		if code := step.visit(); code != http.StatusOK {
			t.Fatalf("%s: status %d", step.name, code)
		}
		if views, days := viewsOf(t, srv, id); views != step.counted || days != step.counted {
			t.Errorf("after %s: %d views (%d in the statistics), want %d", step.name, views, days, step.counted)
		}
	}
	// Other pages of the entry are not views.
	ulli := signedIn(t, srv, "ulli")
	mona := signedIn(t, srv, "mona")
	mona.get(entryURL(id, "edit"))
	if views, _ := viewsOf(t, srv, id); views != 3 {
		t.Errorf("the edit page counted as a view: %d", views)
	}
	// By link counts; a draft is not out yet; a page that is refused never counts.
	signedIn(t, srv, "vera").get(entryURL(unlisted, ""))
	mona.get(entryURL(draft, ""))
	ulli.get(entryURL(draft, ""))
	if rec := signedIn(t, srv, "vera").get(entryURL(draft, "")); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's draft = %d", rec.Code)
	}
	if views, _ := viewsOf(t, srv, unlisted); views != 1 {
		t.Errorf("unlisted entry: %d views, want 1", views)
	}
	if views, days := viewsOf(t, srv, draft); views != 0 || days != 0 {
		t.Errorf("draft: %d views, want 0", views)
	}
	// Counting does not touch the entry itself.
	var updated, created int64
	if err := srv.db.QueryRow("SELECT updated_at, created_at FROM entries WHERE id = ?", id).Scan(&updated, &created); err != nil || updated != created {
		t.Errorf("updated_at moved from %d to %d (%v)", created, updated, err)
	}
	// The home page shows the number.
	if body := signedIn(t, srv, "vera").get("/").Body.String(); !strings.Contains(body, `<span class="num">3 views</span>`) {
		t.Error("the card does not show the views")
	}
}

func TestEntryPageCountsAVisitorOnce(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	id := addEntry(t, srv, "ulli", games, "Farm", store.EntryPublic, true)
	other := addEntry(t, srv, "ulli", games, "Mine", store.EntryPublic, true)
	page := entryURL(id, "")
	from := func(addr string) *client {
		c := newClient(t, srv.Handler())
		c.remoteAddr = addr
		return c
	}
	const chrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	vera := signedIn(t, srv, "vera")
	home, cafe := from("203.0.113.7:4000"), from("198.51.100.9:4000")

	steps := []struct {
		name    string
		visit   func() int
		counted int
	}{
		{"a member", func() int { return vera.get(page).Code }, 1},
		{"the same member again", func() int { return vera.get(page).Code }, 1},
		{"the same member on another device", func() int { return signedIn(t, srv, "vera").get(page, "User-Agent", chrome).Code }, 1},
		{"another member", func() int { return signedIn(t, srv, "olga").get(page).Code }, 2},
		{"a visitor", func() int { return home.get(page).Code }, 3},
		{"the same visitor again", func() int { return home.get(page).Code }, 3},
		{"the same visitor from another port", func() int { return from("203.0.113.7:5123").get(page).Code }, 3},
		{"another browser at the same address", func() int { return home.get(page, "User-Agent", chrome).Code }, 4},
		{"the same browser at another address", func() int { return cafe.get(page).Code }, 5},
		{"a search engine", func() int {
			return cafe.get(page, "User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)").Code
		}, 5},
		{"a link preview", func() int { return from("192.0.2.4:1").get(page, "User-Agent", "WhatsApp/2.23.20.0").Code }, 5},
		{"a command line", func() int { return from("192.0.2.5:1").get(page, "User-Agent", "curl/8.5.0").Code }, 5},
		{"a program that does not say what it is", func() int {
			req := httptest.NewRequest(http.MethodGet, page, nil)
			req.RemoteAddr = "192.0.2.6:1"
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			return rec.Code
		}, 5},
	}
	for _, step := range steps {
		if code := step.visit(); code != http.StatusOK {
			t.Fatalf("%s: status %d", step.name, code)
		}
		if views, days := viewsOf(t, srv, id); views != step.counted || days != step.counted {
			t.Errorf("after %s: %d views (%d in the statistics), want %d", step.name, views, days, step.counted)
		}
	}
	// Having seen one entry does not use up the view of another.
	vera.get(entryURL(other, ""))
	vera.get(entryURL(other, ""))
	if views, _ := viewsOf(t, srv, other); views != 1 {
		t.Errorf("the other entry: %d views, want 1", views)
	}
	// Once the time is over, coming back is a view again.
	srv.views = visits.NewRecent(time.Nanosecond, 10)
	vera.get(page)
	vera.get(page)
	if views, _ := viewsOf(t, srv, id); views != 7 {
		t.Errorf("after the time was over: %d views, want 7", views)
	}
}
