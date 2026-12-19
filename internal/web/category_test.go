package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
)

// filedEntry files a published public entry with tags and field values.
func filedEntry(t *testing.T, srv *Server, owner string, category int64, title, tags string, form url.Values) int64 {
	t.Helper()
	if form == nil {
		form = url.Values{}
	}
	id, err := srv.entries.Create(context.Background(), subjectOf(t, srv, owner), entries.Input{
		CategoryID: category, Title: title, Visibility: store.EntryPublic, Publish: true, Tags: tags, Form: form,
	})
	if err != nil {
		t.Fatalf("create entry %q: %v", title, err)
	}
	return id
}

func optionValue(t *testing.T, field fields.Field, label string) string {
	t.Helper()
	for _, option := range field.Options {
		if option.Label == label {
			return fmt.Sprint(option.ID)
		}
	}
	t.Fatalf("field %q has no option %q", field.Label, label)
	return ""
}

// chipsOf lists the chips of a category page: "All=3*,Farms=2,…" (the
// current one is starred).
func chipsOf(body string) string {
	var chips []string
	for _, m := range regexp.MustCompile(`(?s)<a class="chip-link" href="[^"]*"( aria-current="page")?>(.*?)<span class="chip-count num">(\d+)</span>`).FindAllStringSubmatch(body, -1) {
		name := strings.TrimSpace(regexp.MustCompile(`(?s)<svg.*?</svg>|<[^>]+>`).ReplaceAllString(m[2], ""))
		chip := strings.Join(strings.Fields(name), " ") + "=" + m[3]
		if m[1] != "" {
			chip += "*"
		}
		chips = append(chips, chip)
	}
	return strings.Join(chips, ",")
}

// resultsOf returns the summary line of a category page as text:
// "2 results · Verified · farm".
func resultsOf(body string) string {
	m := regexp.MustCompile(`(?s)<p class="results-summary">(.*?)</p>`).FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	text := strings.ReplaceAll(m[1], `<span class="results-applied">`, " · ")
	return strings.Join(strings.Fields(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(text, "")), " ")
}

// minecraftArchive is a category with fields and a handful of entries.
type minecraftArchive struct {
	srv                     *Server
	games, minecraft, farms int64
	version, mods, tileable fields.Field
	height, notes           fields.Field
	ironFarm, castle, wheat int64
	storage, tower          int64
}

func newMinecraftArchive(t *testing.T) minecraftArchive {
	t.Helper()
	a := minecraftArchive{srv: newTestServer(t)}
	srv := a.srv
	cast(t, srv)
	a.games = addCategory(t, srv, 0, "Games", store.CategoryInherit)
	a.minecraft = addCategory(t, srv, a.games, "Minecraft", store.CategoryInherit)
	a.farms = addCategory(t, srv, a.minecraft, "Farms", store.CategoryInherit)
	a.version = addField(t, srv, a.minecraft, "Version", store.FieldSelect, "1.20", "1.21", "1.22")
	a.mods = addField(t, srv, a.minecraft, "Mods", store.FieldMultiSelect, "Fabric", "Forge")
	a.tileable = addField(t, srv, a.minecraft, "Tileable", store.FieldBool)
	a.height = addField(t, srv, a.minecraft, "Height", store.FieldNumber)
	a.notes = addField(t, srv, a.minecraft, "Notes", store.FieldText)
	v := func(label string) string { return optionValue(t, a.version, label) }
	m := func(label string) string { return optionValue(t, a.mods, label) }
	a.ironFarm = filedEntry(t, srv, "ulli", a.farms, "Iron farm", "iron, farm", url.Values{
		a.version.InputName(): {v("1.21")}, a.mods.InputName(): {m("Fabric"), m("Forge")},
		a.tileable.InputName(): {"yes"}, a.height.InputName(): {"24"}, a.notes.InputName(): {"needs villagers"},
	})
	a.wheat = filedEntry(t, srv, "ulli", a.farms, "Wheat farm", "farm, compact", url.Values{
		a.version.InputName(): {v("1.20")}, a.mods.InputName(): {m("Fabric")}, a.tileable.InputName(): {"no"}, a.height.InputName(): {"6"},
	})
	a.castle = filedEntry(t, srv, "olga", a.minecraft, "Castle", "building", url.Values{
		a.version.InputName(): {v("1.21")}, a.height.InputName(): {"80"},
	})
	a.storage = filedEntry(t, srv, "olga", a.minecraft, "Storage hall", "iron", url.Values{a.version.InputName(): {v("1.20")}})
	a.tower = filedEntry(t, srv, "ulli", a.minecraft, "Tower", "", nil)
	sqlExec(t, srv, "UPDATE entries SET verified_at = 1 WHERE id IN (?, ?)", a.ironFarm, a.castle)
	// Most popular first: Castle (400 views, verified), Storage hall (50 views,
	// 90 downloads), Iron farm (200, verified), Wheat farm (250), Tower.
	for id, views := range map[int64]int{a.castle: 400, a.ironFarm: 200, a.wheat: 250, a.storage: 50} {
		sqlExec(t, srv, "UPDATE entries SET views = ? WHERE id = ?", views, id)
	}
	sqlExec(t, srv, "UPDATE entries SET downloads = 90 WHERE id = ?", a.storage)
	for i, id := range []int64{a.storage, a.castle, a.ironFarm, a.wheat, a.tower} {
		sqlExec(t, srv, "UPDATE entries SET published_at = ? WHERE id = ?", 1000+i, id)
	}
	return a
}

func TestCategoryPageHeadAndChips(t *testing.T) {
	a := newMinecraftArchive(t)
	srv := a.srv
	redstone := addCategory(t, srv, a.minecraft, "Redstone", store.CategoryInherit)
	addCategory(t, srv, a.minecraft, "Staff picks", store.CategoryRoles, store.RoleModerator)
	software := addCategory(t, srv, 0, "Software", store.CategoryInherit)
	addEntry(t, srv, "ulli", redstone, "Hidden draft", store.EntryPublic, false)

	vera := signedIn(t, srv, "vera")
	rec := vera.get("/c/games/minecraft")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<title>Minecraft · FlowShelf</title>", "<h1>Minecraft</h1>",
		`<span class="category-count num">5 entries</span>`,
		`<li><a href="/">Home</a></li>`, `<li><a href="/c/games">Games</a></li>`, `<li aria-current="page">Minecraft</li>`,
		`<nav class="chip-nav" aria-label="Subcategories">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// The chips lead to the subcategories the visitor may see; the numbers
	// are those of the pages behind them.
	if got, want := chipsOf(body), "All=5*,Farms=2,Redstone=0"; got != want {
		t.Errorf("viewer's chips = %q, want %q", got, want)
	}
	for _, hidden := range []string{"Staff picks", "Edit category", "/entries/new", "Hidden draft"} {
		if strings.Contains(body, hidden) {
			t.Errorf("viewer's page shows %q", hidden)
		}
	}
	// Who may see more gets more: the owner's draft counts, staff see their category.
	if got, want := chipsOf(signedIn(t, srv, "ulli").get("/c/games/minecraft").Body.String()), "All=6*,Farms=2,Redstone=1"; got != want {
		t.Errorf("owner's chips = %q, want %q", got, want)
	}
	staff := signedIn(t, srv, "mona").get("/c/games/minecraft").Body.String()
	// Staff count what members count (D-48), plus the category for them.
	if got, want := chipsOf(staff), "All=5*,Farms=2,Redstone=0,Restricted: Staff picks=0"; got != want {
		t.Errorf("moderator's chips = %q, want %q", got, want)
	}
	// A category without subcategories has no chips (an "All" there would
	// lead somewhere else); the breadcrumb leads up.
	leaf := vera.get("/c/games/minecraft/farms").Body.String()
	if strings.Contains(leaf, "chip-nav") {
		t.Errorf("a leaf shows chips: %q", chipsOf(leaf))
	}
	if !strings.Contains(leaf, `<li><a href="/c/games/minecraft">Minecraft</a></li>`) {
		t.Error("the breadcrumb of the leaf does not lead to its parent")
	}
	// A top-level category without subcategories has nothing to offer.
	addEntry(t, srv, "ulli", software, "Tool", store.EntryPublic, true)
	if alone := vera.get("/c/software").Body.String(); strings.Contains(alone, "chip-nav") {
		t.Error("a category without relatives shows chips")
	}
	// Admins get the way to the settings, uploaders the way to file here.
	admin := adminClient(t, srv).get("/c/games/minecraft").Body.String()
	if !strings.Contains(admin, fmt.Sprintf(`href="/settings/categories/%d">Edit category</a>`, a.minecraft)) {
		t.Error("admin gets no link to the category's settings")
	}
	if own := signedIn(t, srv, "ulli").get("/c/games/minecraft").Body.String(); strings.Count(own, fmt.Sprintf(`href="/entries/new?category=%d"`, a.minecraft)) != 1 {
		t.Error("an uploader is not offered exactly one way to add an entry")
	}
}

func TestCategoryPageShowsCards(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	farms := addCategory(t, srv, games, "Farms", store.CategoryInherit)
	ulli := signedIn(t, srv, "ulli")
	with := entryWithPictures(t, ulli, srv, games, "With cover", "public", "publish", finishedPicture(t, ulli, "cover.jpg", jpegPicture(t, 800, 500, 1)))
	below := addEntry(t, srv, "olga", farms, "From below", store.EntryPublic, true)
	sqlExec(t, srv, "UPDATE entries SET views = 1234, verified_at = 1 WHERE id = ?", with)
	sqlExec(t, srv, "UPDATE entries SET views = 1 WHERE id = ?", below)

	body := signedIn(t, srv, "vera").get("/c/games").Body.String()
	picture := fmt.Sprintf("/e/%d/images/%d/", with, pictureIDs(t, srv, with)[0])
	for _, want := range []string{
		fmt.Sprintf(`<a class="card" href="/e/%d">`, with),
		`type="image/avif" srcset="` + picture, `src="` + picture + `card-640.webp" alt=""`,
		`<span class="card-title">With cover</span>`, `<span class="card-where">ulli</span>`, "1.2k views",
		// An entry from a subcategory says where it is filed.
		`<span class="card-where">Farms · olga</span>`, "1 view<",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Count(body, "badge-verified") != 1 {
		t.Error("exactly the verified entry should carry the badge")
	}
	if got := cardTitles(body); got != "With cover,From below" {
		t.Errorf("cards = %q, want the most popular first", got)
	}
}

func TestCategoryFilter(t *testing.T) {
	a := newMinecraftArchive(t)
	vera := signedIn(t, a.srv, "vera")
	v := func(label string) string { return optionValue(t, a.version, label) }
	m := func(label string) string { return optionValue(t, a.mods, label) }
	version, mods, tileable, height, notes := a.version.InputName(), a.mods.InputName(), a.tileable.InputName(), a.height.InputName(), a.notes.InputName()

	for name, tc := range map[string]struct {
		query   string
		cards   string
		summary string
	}{
		"no filter":                     {"", "Castle,Storage hall,Iron farm,Wheat farm,Tower", "5 results"},
		"verified only":                 {"verified=1", "Castle,Iron farm", "2 results · Verified"},
		"one option":                    {version + "=" + v("1.21"), "Castle,Iron farm", "2 results · 1.21"},
		"either option of a select":     {version + "=" + v("1.21") + "&" + version + "=" + v("1.20"), "Castle,Storage hall,Iron farm,Wheat farm", "4 results · 1.20 · 1.21"},
		"every option of a multiselect": {mods + "=" + m("Fabric") + "&" + mods + "=" + m("Forge"), "Iron farm", "1 result · Fabric · Forge"},
		"yes":                           {tileable + "=yes", "Iron farm", "1 result · Tileable"},
		"no":                            {tileable + "=no", "Wheat farm", "1 result · Tileable: no"},
		"at least":                      {height + "_min=20", "Castle,Iron farm", "2 results · Height ≥ 20"},
		"between":                       {height + "_min=5&" + height + "_max=30", "Iron farm,Wheat farm", "2 results · Height 5–30"},
		"text contains":                 {notes + "=villagers", "Iron farm", "1 result · Notes: villagers"},
		"one tag":                       {"tag=farm", "Iron farm,Wheat farm", "2 results · farm"},
		"two tags":                      {"tag=farm&tag=iron", "Iron farm", "1 result · farm · iron"},
		"search within":                 {"q=farm", "Wheat farm,Iron farm", "2 results · “farm”"},
		"everything at once": {"q=farm&verified=1&tag=iron&" + version + "=" + v("1.21") + "&" + height + "_max=30", "Iron farm",
			"1 result · “farm” · Verified · 1.21 · Height ≤ 30 · iron"},
		"nothing fits": {"verified=1&tag=compact", "", "0 results · Verified · compact"},
	} {
		rec := vera.get("/c/games/minecraft?" + tc.query)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", name, rec.Code)
			continue
		}
		body := rec.Body.String()
		if got := cardTitles(body); got != tc.cards {
			t.Errorf("%s: cards = %q, want %q", name, got, tc.cards)
		}
		if got := resultsOf(body); got != tc.summary {
			t.Errorf("%s: summary = %q, want %q", name, got, tc.summary)
		}
		// The head keeps counting the whole category.
		if !strings.Contains(body, `<span class="category-count num">5 entries</span>`) {
			t.Errorf("%s: the page head no longer counts the category", name)
		}
	}

	// A subcategory narrows by itself and inherits the fields.
	sub := vera.get("/c/games/minecraft/farms?" + version + "=" + v("1.20")).Body.String()
	if got := cardTitles(sub); got != "Wheat farm" {
		t.Errorf("filter in the subcategory = %q", got)
	}
	// The parent category has none of these fields: the parameter is ignored there.
	if got := cardTitles(vera.get("/c/games?" + version + "=" + v("1.20")).Body.String()); got != "Castle,Storage hall,Iron farm,Wheat farm,Tower" {
		t.Errorf("a field of a subcategory narrows the parent: %q", got)
	}
}

func TestCategoryFilterForm(t *testing.T) {
	a := newMinecraftArchive(t)
	vera := signedIn(t, a.srv, "vera")
	version, mods := a.version.InputName(), a.mods.InputName()
	v121, v122 := optionValue(t, a.version, "1.21"), optionValue(t, a.version, "1.22")

	plain := vera.get("/c/games/minecraft").Body.String()
	for _, want := range []string{
		// A plain GET form: it works without scripts.
		`<form id="filters" class="panel filter" method="get" action="/c/games/minecraft"`,
		`<noscript><button class="btn btn-primary" type="submit">Apply filters</button></noscript>`,
		`<label class="label" for="filter-q">Search in Minecraft</label>`,
		// Every control has a name people can read.
		`<legend class="label">Version</legend>`, `<legend class="label">Mods</legend>`, `<legend class="label">Tileable</legend>`,
		`<legend class="label">Height</legend>`, `aria-label="Height, at least"`, `aria-label="Height, at most"`,
		`for="` + a.notes.InputName() + `">Notes contains</label>`, `<legend class="label">Tags</legend>`,
		// Sorting belongs to the same form although it sits above the cards.
		`name="sort" form="filters"`, `<label class="label" for="sort">Sort</label>`,
		`<noscript><button class="btn btn-secondary" type="submit" form="filters">Sort entries</button></noscript>`,
	} {
		if !strings.Contains(strings.Join(strings.Fields(plain), " "), want) {
			t.Errorf("filter lacks %q", want)
		}
	}
	// Choices come with the number of entries behind them; an option nobody
	// uses is not offered.
	choice := func(body, name, value string) string {
		m := regexp.MustCompile(`(?s)<input type="checkbox" name="` + name + `" value="` + value + `"( checked)?/?>\s*<span class="filter-check-label">([^<]*)</span>\s*<span class="filter-n num">(\d+)</span>`).FindStringSubmatch(body)
		if m == nil {
			return "missing"
		}
		return m[2] + "=" + m[3] + strings.TrimSpace(m[1])
	}
	if got := choice(plain, version, v121); got != "1.21=2" {
		t.Errorf("option 1.21: %s", got)
	}
	if got := choice(plain, mods, optionValue(t, a.mods, "Fabric")); got != "Fabric=2" {
		t.Errorf("option Fabric: %s", got)
	}
	if got := choice(plain, version, v122); got != "missing" {
		t.Errorf("an unused option is offered: %s", got)
	}
	if !regexp.MustCompile(`(?s)Verified only</span>\s*<span class="filter-n num">2</span>`).MatchString(plain) {
		t.Error("the verified switch does not say how many entries are verified")
	}
	tagsOffered := regexp.MustCompile(`name="tag" value="([^"]*)"`).FindAllStringSubmatch(plain, -1)
	var names []string
	for _, m := range tagsOffered {
		names = append(names, m[1])
	}
	if got := strings.Join(names, ","); got != "farm,iron,building,compact" {
		t.Errorf("tags offered = %q, want the most used first", got)
	}
	if strings.Contains(plain, "Clear filters") || strings.Contains(plain, "Best match") {
		t.Error("the unfiltered page offers to clear filters or to sort by match")
	}

	// The form shows the state of the address.
	query := "q=farm&verified=1&tag=iron&tag=rare&" + version + "=" + v121 + "&" + version + "=" + v122 + "&" + a.height.InputName() + "_max=30&" + a.tileable.InputName() + "=yes&sort=newest"
	set := vera.get("/c/games/minecraft?" + query).Body.String()
	for _, want := range []string{
		`name="q" value="farm"`, `name="verified" value="1" checked`,
		`name="tag" value="iron" checked`, `name="tag" value="rare" checked`, // a required tag stays visible although it is rare
		`name="` + a.height.InputName() + `_max" value="30"`,
		`name="` + a.tileable.InputName() + `" value="yes" checked`,
		`<option value="newest" selected>Newest</option>`, `<option value="">Best match</option>`, `<option value="popular">Most popular</option>`,
		`<a class="filter-clear" href="/c/games/minecraft">Clear filters</a>`,
	} {
		if !strings.Contains(set, want) {
			t.Errorf("filled form lacks %q", want)
		}
	}
	if got := choice(set, version, v121); got != "1.21=2checked" {
		t.Errorf("chosen option: %s", got)
	}
	if got := choice(set, version, v122); got != "1.22=0checked" {
		t.Errorf("a chosen option without entries must stay so it can be removed: %s", got)
	}
	// The number of active conditions is on the button that opens the filter.
	if !regexp.MustCompile(`(?s)<span id="filter-count" class="filters-active num">\s*7\s*<span class="visually-hidden">active</span>`).MatchString(set) {
		t.Error("the filter button does not count the active conditions")
	}
	// Nothing fits: one explanation and a way out.
	none := vera.get("/c/games/minecraft?verified=1&tag=compact").Body.String()
	if !strings.Contains(none, "No entries match") || !strings.Contains(none, `<a class="btn btn-secondary" href="/c/games/minecraft">Clear filters</a>`) || strings.Contains(none, "No entries yet") {
		t.Error("no match: expected an explanation with a way to clear the filters")
	}
}

func TestCategorySorting(t *testing.T) {
	a := newMinecraftArchive(t)
	vera := signedIn(t, a.srv, "vera")
	for query, want := range map[string]string{
		"":                        "Castle,Storage hall,Iron farm,Wheat farm,Tower",
		"sort=popular":            "Castle,Storage hall,Iron farm,Wheat farm,Tower",
		"sort=newest":             "Tower,Wheat farm,Iron farm,Castle,Storage hall",
		"sort=downloads":          "Storage hall,Tower,Wheat farm,Iron farm,Castle",
		"sort=nonsense":           "Castle,Storage hall,Iron farm,Wheat farm,Tower",
		"q=farm&sort=popular":     "Iron farm,Wheat farm",
		"q=farm&sort=newest":      "Wheat farm,Iron farm",
		"tag=iron&sort=downloads": "Storage hall,Iron farm",
	} {
		if got := cardTitles(vera.get("/c/games/minecraft?" + query).Body.String()); got != want {
			t.Errorf("?%s: %q, want %q", query, got, want)
		}
	}
	// The control sends no value for the default order, so a search that is
	// typed while "Most popular" is chosen comes back by best match.
	for query, want := range map[string]string{
		"sort=":        "Castle,Storage hall,Iron farm,Wheat farm,Tower",
		"q=farm&sort=": "Wheat farm,Iron farm",
	} {
		if got := cardTitles(vera.get("/c/games/minecraft?"+query, "HX-Request", "true", "HX-Target", "results").Body.String()); got != want {
			t.Errorf("?%s: %q, want %q", query, got, want)
		}
	}
	plain := vera.get("/c/games/minecraft").Body.String()
	if !strings.Contains(plain, `<option value="" selected>Most popular</option>`) ||
		!strings.Contains(plain, `<option value="newest">Newest</option>`) || !strings.Contains(plain, `<option value="downloads">Most downloaded</option>`) {
		t.Error("the sort control does not offer the three orders with the default chosen")
	}
	if searched := vera.get("/c/games/minecraft?q=farm").Body.String(); !strings.Contains(searched, `<option value="" selected>Best match</option>`) {
		t.Error("a search is not sorted by best match unless asked")
	}
}

func TestCategoryPagerKeepsTheFilter(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	for i := 1; i <= entries.DefaultPerPage*2+5; i++ {
		filedEntry(t, srv, "ulli", games, fmt.Sprintf("farm-%02d", i), "farm", nil)
	}
	filedEntry(t, srv, "ulli", games, "other", "", nil)
	vera := signedIn(t, srv, "vera")

	second := vera.get("/c/games?tag=farm&sort=newest&page=2").Body.String()
	if got := strings.Count(second, `class="card" href="/e/`); got != entries.DefaultPerPage {
		t.Errorf("page 2 shows %d cards, want %d", got, entries.DefaultPerPage)
	}
	for _, want := range []string{
		"53 results", `href="/c/games?sort=newest&amp;tag=farm" rel="prev"`, `href="/c/games?sort=newest&amp;tag=farm&amp;page=3" rel="next"`,
		`href="/c/games?sort=newest&amp;tag=farm&amp;page=2" aria-label="Page 2" aria-current="page">2</a>`,
		`href="/c/games?sort=newest&amp;tag=farm&amp;page=3" aria-label="Page 3">3</a>`, "Page 2 of 3",
	} {
		if !strings.Contains(second, want) {
			t.Errorf("page 2 lacks %q", want)
		}
	}
	// The last page holds the rest, and a page past the end shows the last.
	for _, target := range []string{"/c/games?tag=farm&page=3", "/c/games?tag=farm&page=99"} {
		body := vera.get(target).Body.String()
		if got := strings.Count(body, `class="card" href="/e/`); got != 5 {
			t.Errorf("%s shows %d cards, want 5", target, got)
		}
	}
}

func TestCategoryFilterAddresses(t *testing.T) {
	a := newMinecraftArchive(t)
	vera := signedIn(t, a.srv, "vera")
	version, height := a.version.InputName(), a.height.InputName()
	v121 := optionValue(t, a.version, "1.21")

	// What a form sends: every field, most of them empty. HTMX is told the
	// address worth keeping; the answer still holds the whole page, of which
	// it takes the results.
	sent := "/c/games/minecraft?q=&verified=1&" + version + "=" + v121 + "&" + height + "_min=&" + height + "_max=&" + a.notes.InputName() + "=&" + a.tileable.InputName() + "=&sort="
	rec := vera.get(sent, "HX-Request", "true", "HX-Target", "results")
	wantURL := "/c/games/minecraft?" + version + "=" + v121 + "&verified=1"
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Push-Url") != wantURL {
		t.Errorf("HTMX filter: %d, HX-Push-Url = %q, want %q", rec.Code, rec.Header().Get("HX-Push-Url"), wantURL)
	}
	if body := rec.Body.String(); !strings.Contains(body, `<section id="results"`) || !strings.Contains(body, `id="filter-foot"`) || !strings.Contains(body, `id="filter-count"`) {
		t.Error("the answer lacks the parts HTMX swaps")
	}
	// Without scripts the browser is sent to the same clean address.
	plain := vera.get(sent)
	if plain.Code != http.StatusSeeOther || plain.Header().Get("Location") != wantURL {
		t.Errorf("plain form: %d → %q, want 303 → %q", plain.Code, plain.Header().Get("Location"), wantURL)
	}
	if rec := vera.get(wantURL); rec.Code != http.StatusOK || rec.Header().Get("HX-Push-Url") != "" {
		t.Errorf("the clean address: %d, HX-Push-Url %q", rec.Code, rec.Header().Get("HX-Push-Url"))
	}
	// A non-default order and the search stay in the address.
	rec = vera.get("/c/games/minecraft?q=+Farm++&sort=newest&tag=Iron&tag=iron&tag=", "HX-Request", "true", "HX-Target", "results")
	if got, want := rec.Header().Get("HX-Push-Url"), "/c/games/minecraft?q=Farm&sort=newest&tag=iron"; got != want {
		t.Errorf("HX-Push-Url = %q, want %q", got, want)
	}
	// Going back in history asks for the whole page and must not be redirected by a header.
	if rec := vera.get(wantURL, "HX-Request", "true", "HX-History-Restore-Request", "true"); rec.Header().Get("HX-Push-Url") != "" {
		t.Error("a history request is given a new address")
	}

	// Addresses are typed and edited by hand: nothing in them breaks the page
	// or is taken for more than a value.
	for _, query := range []string{
		"page=abc", "page=-3", "page=999999999999999999999", version + "=999999", version + "=abc", version + "=1%27%20OR%201=1",
		height + "_min=abc", height + "_min=1e999", "tag=%27%29%20OR%201%3D1--", "tag=" + strings.Repeat("x", 500),
		"q=%22%29%20OR%20title%3A%2A", "q=" + strings.Repeat("a", 5000), "verified=yes", "f999=1", "sort=%27",
		strings.Repeat("tag=t&", 200),
	} {
		rec := vera.get("/c/games/minecraft?" + query)
		if rec.Code != http.StatusOK {
			t.Errorf("?%.40s: status %d", query, rec.Code)
		}
	}
	// Values a filter does not know do not narrow.
	if got := cardTitles(vera.get("/c/games/minecraft?" + version + "=999999&verified=yes&f999=1").Body.String()); got != "Castle,Storage hall,Iron farm,Wheat farm,Tower" {
		t.Errorf("unknown values narrow the listing: %q", got)
	}
	// What was typed comes back as text, never as markup.
	body := vera.get(`/c/games/minecraft?q=%3Cscript%3Ealert(1)%3C/script%3E&tag=%22%3E%3Cimg+src%3Dx%3E`).Body.String()
	for _, bad := range []string{"<script>alert(1)", "<img src=x>", `"><img`} {
		if strings.Contains(body, bad) {
			t.Errorf("the page echoes %q unescaped", bad)
		}
	}
}

func TestCategoryFilterShowsNothingHidden(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	staff := addCategory(t, srv, games, "Staff", store.CategoryRoles, store.RoleModerator)
	version := addField(t, srv, games, "Version", store.FieldSelect, "1.20", "1.21")
	v120, v121 := optionValue(t, version, "1.20"), optionValue(t, version, "1.21")
	filedEntry(t, srv, "ulli", games, "Public one", "open", url.Values{version.InputName(): {v120}})
	// Three kinds of entries a visitor must not learn about: a draft, a
	// private entry and one in a category for staff.
	create := func(owner string, in entries.Input) {
		if _, err := srv.entries.Create(context.Background(), subjectOf(t, srv, owner), in); err != nil {
			t.Fatal(err)
		}
	}
	create("ulli", entries.Input{CategoryID: games, Title: "Secret draft", Visibility: store.EntryPublic, Tags: "drafttag", Form: url.Values{version.InputName(): {v121}}})
	create("ulli", entries.Input{CategoryID: games, Title: "Secret private", Visibility: store.EntryPrivate, Publish: true, Tags: "privatetag", Form: url.Values{version.InputName(): {v121}}})
	create("mona", entries.Input{CategoryID: staff, Title: "Secret staff", Visibility: store.EntryPublic, Publish: true, Tags: "stafftag", Form: url.Values{version.InputName(): {v121}}})
	sqlExec(t, srv, "UPDATE entries SET verified_at = 1 WHERE title LIKE 'Secret%'")

	anon := newClient(t, srv.Handler())
	for _, query := range []string{
		"", "verified=1", "tag=drafttag", "tag=privatetag", "tag=stafftag", version.InputName() + "=" + v121,
		"q=secret", "sort=newest", "sort=downloads",
	} {
		body := anon.get("/c/games?" + query).Body.String()
		for _, hidden := range []string{"Secret", "drafttag", "privatetag", "stafftag", "/c/games/staff"} {
			// What the visitor typed is echoed; nothing else may name it.
			if strings.Contains(body, hidden) && !strings.Contains(query, hidden) {
				t.Errorf("?%s: a visitor's page names %q", query, hidden)
			}
		}
		if strings.Contains(body, `value="`+v121+`"`) && !strings.Contains(query, v121) {
			t.Errorf("?%s: an option only hidden entries use is offered", query)
		}
		if !strings.Contains(body, `<span class="category-count num">1 entry</span>`) {
			t.Errorf("?%s: the count gives hidden entries away", query)
		}
	}
	if !regexp.MustCompile(`(?s)Verified only</span>\s*<span class="filter-n num">0</span>`).MatchString(anon.get("/c/games").Body.String()) {
		t.Error("the verified count includes hidden entries")
	}
	// The plain page is for search engines, its filtered and re-sorted copies are not.
	for target, want := range map[string]string{"/c/games": "", "/c/games?page=2": "", "/c/games?tag=open": "noindex", "/c/games?sort=newest": "noindex", "/c/games?q=public": "noindex"} {
		if got := anon.get(target).Header().Get("X-Robots-Tag"); got != want {
			t.Errorf("%s: X-Robots-Tag = %q, want %q", target, got, want)
		}
	}
	// The owner finds the own entries, marked, and nothing of the others'.
	own := signedIn(t, srv, "ulli").get("/c/games?tag=drafttag").Body.String()
	if cardTitles(own) != "Secret draft" || !strings.Contains(own, `<span class="badge badge-dashed">Draft</span>`) {
		t.Errorf("the owner does not find the own draft by its tag: %q", cardTitles(own))
	}
	if all := signedIn(t, srv, "ulli").get("/c/games").Body.String(); strings.Contains(all, "Secret staff") || strings.Contains(all, "stafftag") || !strings.Contains(all, `<span class="badge badge-dark">Private</span>`) {
		t.Error("the owner's page shows staff entries or lacks the mark of the own private entry")
	}
	// The category for staff does not exist for anyone else, filtered or not.
	if rec := anon.get("/c/games/staff?verified=1"); rec.Code != http.StatusNotFound {
		t.Errorf("hidden category with a filter = %d", rec.Code)
	}
}

func TestCategoryPageLoadsNothingForeign(t *testing.T) {
	a := newMinecraftArchive(t)
	for name, c := range map[string]*client{"viewer": signedIn(t, a.srv, "vera"), "admin": adminClient(t, a.srv)} {
		for _, target := range []string{"/c/games/minecraft", "/c/games/minecraft?tag=farm&sort=newest", "/c/games/minecraft?verified=1&tag=compact", "/c/games"} {
			body := c.get(target).Body.String()
			if m := regexp.MustCompile(`(?i)(src|href|srcset|action)="(https?:)?//[^"]*"`).FindString(body); m != "" {
				t.Errorf("%s %s: external resource referenced: %s", name, target, m)
			}
			if inlineStyle.MatchString(body) || inlineEvent.MatchString(body) {
				t.Errorf("%s %s: inline style or event handler", name, target)
			}
			// Every HTMX request repeats an address a plain form or link has too.
			for _, m := range regexp.MustCompile(`hx-get="([^"]*)"`).FindAllStringSubmatch(body, -1) {
				if m[1] != "/c/games/minecraft" && m[1] != "/c/games" {
					t.Errorf("%s %s: HTMX asks for %q", name, target, m[1])
				}
			}
			if strings.Count(body, `aria-current="true"`) > 1 {
				t.Errorf("%s %s: more than one current navbar section", name, target)
			}
		}
	}
}
