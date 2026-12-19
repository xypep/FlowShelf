package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
)

// addCategory creates a category directly through the service.
func addCategory(t *testing.T, srv *Server, parent int64, name string, visibility store.CategoryVisibility, roles ...string) int64 {
	t.Helper()
	p := categories.Params{Name: name, Visibility: visibility, Roles: roles}
	if parent != 0 {
		p.ParentID = &parent
	}
	c, err := srv.categories.Create(context.Background(), p)
	if err != nil {
		t.Fatalf("create category %q: %v", name, err)
	}
	return c.ID
}

func categoryPaths(t *testing.T, srv *Server) string {
	t.Helper()
	tree, err := srv.categories.Tree(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, n := range tree.Flat() {
		paths = append(paths, n.Path)
	}
	return strings.Join(paths, " ")
}

func catURL(id int64, action string) string {
	target := "/settings/categories/" + strconv.FormatInt(id, 10)
	if action != "" {
		target += "/" + action
	}
	return target
}

// ---- Administration --------------------------------------------------------

func TestCategoryAdminRequiresAdmin(t *testing.T) {
	srv := newTestServer(t)
	id := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	gets := []string{"/settings/categories", catURL(id, "")}
	posts := []string{"/settings/categories", catURL(id, ""), catURL(id, "up"), catURL(id, "down"), catURL(id, "delete")}

	anon := newClient(t, srv.Handler())
	mod := newClient(t, srv.Handler())
	mod.login("mona", adminPassword)
	for _, path := range gets {
		if rec := anon.get(path); rec.Code != http.StatusSeeOther {
			t.Errorf("anonymous GET %s = %d, want 303", path, rec.Code)
		}
		if rec := mod.get(path); rec.Code != http.StatusForbidden {
			t.Errorf("moderator GET %s = %d, want 403", path, rec.Code)
		}
	}
	form := url.Values{"name": {"Hacked"}, "visibility": {"inherit"}}
	for _, path := range posts {
		if rec := anon.post(path, form); rec.Code != http.StatusUnauthorized {
			t.Errorf("anonymous POST %s = %d, want 401", path, rec.Code)
		}
		if rec := mod.post(path, form); rec.Code != http.StatusForbidden {
			t.Errorf("moderator POST %s = %d, want 403", path, rec.Code)
		}
	}
	if got := categoryPaths(t, srv); got != "games" {
		t.Errorf("tree changed by unauthorised requests: %s", got)
	}
}

func TestAdminCreatesCategories(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)

	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "No categories yet") {
		t.Error("empty state missing")
	}
	rec := admin.post("/settings/categories", url.Values{"name": {"Games"}, "visibility": {"inherit"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/categories" {
		t.Fatalf("create = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	body := admin.get("/settings/categories").Body.String()
	if !strings.Contains(body, "Category created.") || !strings.Contains(body, `href="/c/games"`) {
		t.Error("created category or confirmation missing on the page")
	}
	tree, _ := srv.categories.Tree(context.Background())
	games := tree.ByPath("games")

	// A subcategory with its own address and a role rule.
	rec = admin.post("/settings/categories", url.Values{
		"name": {"Family films"}, "slug": {"films"}, "parent": {strconv.FormatInt(games.ID, 10)},
		"description": {"Only for us"}, "visibility": {"roles"}, "roles": {store.RoleCustom1, store.RoleCustom2},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create subcategory = %d", rec.Code)
	}
	tree, _ = srv.categories.Tree(context.Background())
	films := tree.ByPath("games/films")
	if films == nil || films.Description != "Only for us" || films.Visibility != store.CategoryRoles || len(films.Roles) != 2 {
		t.Fatalf("subcategory = %+v", films)
	}
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "Only Custom role 1, Custom role 2") {
		t.Error("role rule is not shown in the tree")
	}
}

func TestCategoryFormErrorsKeepTheInput(t *testing.T) {
	srv := newTestServer(t)
	addCategory(t, srv, 0, "Games", store.CategoryInherit)
	admin := adminClient(t, srv)

	rec := admin.post("/settings/categories", url.Values{
		"name": {"Games"}, "description": {"A second one"}, "visibility": {"roles"},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"already uses this address", "Choose at least one role.",
		`name="name" type="text" value="Games"`, `value="A second one"`,
		`name="visibility" value="roles" checked`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for name, form := range map[string]url.Values{
		"no name":        {"name": {""}, "visibility": {"inherit"}},
		"bad parent":     {"name": {"X"}, "parent": {"abc"}, "visibility": {"inherit"}},
		"unknown parent": {"name": {"X"}, "parent": {"4711"}, "visibility": {"inherit"}},
		"bad visibility": {"name": {"X"}, "visibility": {"world"}},
		"no visibility":  {"name": {"X"}},
		"forged role":    {"name": {"X"}, "visibility": {"roles"}, "roles": {"admin"}},
		"bad slug":       {"name": {"X"}, "slug": {"../etc"}, "visibility": {"inherit"}},
	} {
		if rec := admin.post("/settings/categories", form); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", name, rec.Code)
		}
	}
	if got := categoryPaths(t, srv); got != "games" {
		t.Errorf("invalid forms created categories: %s", got)
	}
}

func TestAdminEditsAndMovesCategory(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	addCategory(t, srv, minecraft, "Farms", store.CategoryInherit)
	archive := addCategory(t, srv, 0, "Archive", store.CategoryInherit)
	admin := adminClient(t, srv)

	// The edit form shows the stored values; the category itself and its
	// subtree cannot be chosen as parent.
	body := admin.get(catURL(minecraft, "")).Body.String()
	for _, want := range []string{
		"<h1>Edit Minecraft</h1>", `name="slug" type="text" value="minecraft"`,
		`<option value="` + strconv.FormatInt(games, 10) + `" selected>Games</option>`,
		`<option value="` + strconv.FormatInt(minecraft, 10) + `" disabled>Games / Minecraft</option>`,
		`disabled>Games / Minecraft / Farms</option>`,
		`<option value="` + strconv.FormatInt(archive, 10) + `">Archive</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}

	// Rename, new address, new parent in one go.
	rec := admin.post(catURL(minecraft, ""), url.Values{
		"name": {"Minecraft Java"}, "slug": {"mc"}, "parent": {strconv.FormatInt(archive, 10)}, "visibility": {"members"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body.String())
	}
	if got := categoryPaths(t, srv); got != "games archive archive/mc archive/mc/farms" {
		t.Errorf("tree = %s", got)
	}
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "Category saved.") ||
		!strings.Contains(body, "Members only") || !strings.Contains(body, "Inherited: members only") {
		t.Error("tree page does not reflect the change")
	}

	// Moving a category below itself is refused with a message at the field.
	farms := func() int64 {
		tree, _ := srv.categories.Tree(context.Background())
		return tree.ByPath("archive/mc/farms").ID
	}()
	rec = admin.post(catURL(minecraft, ""), url.Values{
		"name": {"Minecraft Java"}, "slug": {"mc"}, "parent": {strconv.FormatInt(farms, 10)}, "visibility": {"members"},
	})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "cannot be moved into itself") {
		t.Errorf("cycle = %d", rec.Code)
	}
	// Top level again via the empty parent value.
	rec = admin.post(catURL(minecraft, ""), url.Values{"name": {"Minecraft Java"}, "slug": {"mc"}, "parent": {""}, "visibility": {"inherit"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("move to top = %d", rec.Code)
	}
	if got := categoryPaths(t, srv); got != "games archive mc mc/farms" {
		t.Errorf("tree = %s", got)
	}

	if rec := admin.get(catURL(9999, "")); rec.Code != http.StatusNotFound {
		t.Errorf("edit unknown = %d, want 404", rec.Code)
	}
	if rec := admin.post(catURL(9999, ""), url.Values{"name": {"X"}, "visibility": {"inherit"}}); rec.Code != http.StatusNotFound {
		t.Errorf("update unknown = %d, want 404", rec.Code)
	}
	if rec := admin.get("/settings/categories/abc"); rec.Code != http.StatusNotFound {
		t.Errorf("non-numeric id = %d, want 404", rec.Code)
	}
}

func TestAdminReordersCategories(t *testing.T) {
	srv := newTestServer(t)
	a := addCategory(t, srv, 0, "A", store.CategoryInherit)
	addCategory(t, srv, 0, "B", store.CategoryInherit)
	c := addCategory(t, srv, 0, "C", store.CategoryInherit)
	admin := adminClient(t, srv)

	body := admin.get("/settings/categories").Body.String()
	if !strings.Contains(body, `disabled aria-label="Move A up"`) || !strings.Contains(body, `disabled aria-label="Move C down"`) {
		t.Error("edge buttons should be disabled")
	}
	if rec := admin.post(catURL(c, "up"), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("move up = %d", rec.Code)
	}
	if rec := admin.post(catURL(a, "down"), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("move down = %d", rec.Code)
	}
	if got := categoryPaths(t, srv); got != "c a b" {
		t.Errorf("order = %s, want c a b", got)
	}
	admin.post(catURL(9999, "up"), nil)
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "no longer exists") {
		t.Error("no message for an unknown category")
	}
}

func TestAdminDeletesOnlyEmptyCategories(t *testing.T) {
	srv := newTestServer(t)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	admin := adminClient(t, srv)

	if body := admin.get(catURL(games, "")).Body.String(); !strings.Contains(body, `class="btn btn-danger" type="submit" disabled`) {
		t.Error("delete button should be disabled for a category with subcategories")
	}
	// Even a forged request cannot delete it.
	admin.post(catURL(games, "delete"), nil)
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "has subcategories") {
		t.Error("no explanation after a refused delete")
	}
	if got := categoryPaths(t, srv); got != "games games/minecraft" {
		t.Fatalf("tree = %s", got)
	}
	if rec := admin.post(catURL(minecraft, "delete"), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete leaf = %d", rec.Code)
	}
	if rec := admin.post(catURL(games, "delete"), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete emptied parent = %d", rec.Code)
	}
	if got := categoryPaths(t, srv); got != "" {
		t.Errorf("tree = %q, want empty", got)
	}
	if body := admin.get("/settings/categories").Body.String(); !strings.Contains(body, "Category deleted.") {
		t.Error("confirmation missing")
	}
}

func TestCategoryNamesAreEscaped(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	rec := admin.post("/settings/categories", url.Values{
		"name": {`<script>alert(1)</script>`}, "slug": {"x"}, "description": {`"><img src=x onerror=alert(2)>`}, "visibility": {"inherit"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create = %d", rec.Code)
	}
	for _, path := range []string{"/", "/c/x", "/settings/categories"} {
		body := admin.get(path).Body.String()
		if strings.Contains(body, "<script>alert(1)") || strings.Contains(body, "<img src=x") {
			t.Errorf("%s: markup from a category name reached the page unescaped", path)
		}
		if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
			t.Errorf("%s: escaped name not found", path)
		}
	}
}

// ---- Public pages ----------------------------------------------------------

func TestCategoryPagesBySlugPath(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	minecraft := addCategory(t, srv, games, "Minecraft", store.CategoryInherit)
	addCategory(t, srv, minecraft, "Schematics", store.CategoryInherit)
	anon := newClient(t, srv.Handler())

	rec := anon.get("/c/games/minecraft/schematics")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<title>Schematics · FlowShelf</title>", "<h1>Schematics</h1>",
		`<li><a href="/c/games">Games</a></li>`, `<li><a href="/c/games/minecraft">Minecraft</a></li>`,
		`<li aria-current="page">Schematics</li>`, "No entries yet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("category page lacks %q", want)
		}
	}
	if strings.Contains(body, "Edit category") {
		t.Error("visitor sees the admin link")
	}
	// Parent pages list their subcategories, the home page the top level.
	if body := anon.get("/c/games").Body.String(); !strings.Contains(body, `aria-label="Subcategories"`) ||
		!regexp.MustCompile(`<a class="chip-link" href="/c/games/minecraft">\s*Minecraft\s*<span class="chip-count num">0</span>`).MatchString(body) {
		t.Error("parent page does not list its subcategory")
	}
	if body := anon.get("/").Body.String(); !strings.Contains(body, `href="/c/games"`) {
		t.Error("home page does not list the top-level category")
	}
	if rec := anon.get("/c/games/"); rec.Code != http.StatusOK {
		t.Errorf("trailing slash = %d, want 200", rec.Code)
	}
	for _, path := range []string{"/c/", "/c/nope", "/c/games/nope", "/c/minecraft", "/c/games/minecraft/schematics/more", "/c/GAMES"} {
		if rec := anon.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	if body := adminClient(t, srv).get("/c/games").Body.String(); !strings.Contains(body, `href="`+catURL(games, "")+`">Edit category</a>`) {
		t.Error("admin does not get the edit link")
	}
}

func TestCategoryVisibilityOnPages(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	beta := addCategory(t, srv, games, "Beta", store.CategoryMembers)
	addCategory(t, srv, beta, "Leaks", store.CategoryInherit)
	media := addCategory(t, srv, 0, "Media", store.CategoryRoles, store.RoleCustom1)
	addCategory(t, srv, media, "Series", store.CategoryInherit)

	addUser(t, srv, "vera", store.RoleViewer, store.UserActive)
	addUser(t, srv, "fam", store.RoleCustom1, store.UserActive)
	addUser(t, srv, "mona", store.RoleModerator, store.UserActive)
	visitors := map[string]*client{"anonymous": newClient(t, srv.Handler()), "admin": adminClient(t, srv)}
	for _, name := range []string{"vera", "fam", "mona"} {
		c := newClient(t, srv.Handler())
		c.login(name, adminPassword)
		visitors[name] = c
	}

	// path → who gets the page; everyone else must get a plain 404.
	pages := map[string]string{
		"/c/games":            "anonymous vera fam mona admin",
		"/c/games/beta":       "vera fam mona admin",
		"/c/games/beta/leaks": "vera fam mona admin",
		"/c/media":            "fam admin",
		"/c/media/series":     "fam admin",
	}
	for path, allowed := range pages {
		for name, c := range visitors {
			want := http.StatusNotFound
			if strings.Contains(" "+allowed+" ", " "+name+" ") {
				want = http.StatusOK
			}
			if rec := c.get(path); rec.Code != want {
				t.Errorf("%s as %s = %d, want %d", path, name, rec.Code, want)
			}
		}
	}

	// Hidden categories are not even mentioned in lists.
	// (The page's theme script contains "matchMedia", so look for the link and the label.)
	mentionsMedia := func(body string) bool {
		return strings.Contains(body, "/c/media") || strings.Contains(body, ">Media<")
	}
	if body := visitors["anonymous"].get("/").Body.String(); mentionsMedia(body) || !strings.Contains(body, `href="/c/games"`) {
		t.Error("home page for visitors should list Games only")
	}
	if body := visitors["anonymous"].get("/c/games").Body.String(); strings.Contains(body, "/c/games/beta") || strings.Contains(body, ">Beta<") {
		t.Error("members-only subcategory is listed for a visitor")
	}
	if body := visitors["vera"].get("/").Body.String(); mentionsMedia(body) {
		t.Error("role-restricted category is listed for a member without the role")
	}
	// The home page lists the category for the allowed role, marked as
	// restricted; opened in the viewer it links to its page. (Since 4.2 the
	// list switches the viewer, so the link to the page is in the opened category.)
	body := visitors["fam"].get("/").Body.String()
	if !mentionsMedia(body) || !strings.Contains(body, "Restricted") {
		t.Error("the allowed role should see the category, marked as restricted")
	}
	body = visitors["fam"].get("/?c=media").Body.String()
	if !strings.Contains(body, `href="/c/media"`) || !strings.Contains(body, "Restricted") {
		t.Error("the allowed role should be able to open the restricted category from the home page")
	}
	// Asking for a hidden category by name shows nothing of it either.
	for _, name := range []string{"anonymous", "vera"} {
		if body := visitors[name].get("/?c=media").Body.String(); mentionsMedia(body) || strings.Contains(body, "c=media") {
			t.Errorf("%s: the home page opens a hidden category when asked for it by name", name)
		}
	}
	// A hidden page looks exactly like a missing one.
	hidden := visitors["anonymous"].get("/c/media").Body.String()
	missing := visitors["anonymous"].get("/c/nothing").Body.String()
	if hidden != missing {
		t.Error("a hidden category can be told apart from a missing one")
	}
}

func TestCategoryPagesInPrivateMode(t *testing.T) {
	srv := newTestServer(t) // private
	addCategory(t, srv, 0, "Games", store.CategoryInherit)
	anon := newClient(t, srv.Handler())
	if rec := anon.get("/c/games"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anonymous GET = %d → %q, want redirect to sign-in", rec.Code, rec.Header().Get("Location"))
	}
	addUser(t, srv, "vera", store.RoleViewer, store.UserActive)
	anon.login("vera", adminPassword)
	if rec := anon.get("/c/games"); rec.Code != http.StatusOK {
		t.Errorf("member GET = %d, want 200", rec.Code)
	}
}

func TestHomeEmptyState(t *testing.T) {
	srv := newTestServer(t)
	addUser(t, srv, "vera", store.RoleViewer, store.UserActive)
	member := newClient(t, srv.Handler())
	member.login("vera", adminPassword)
	body := member.get("/").Body.String()
	if !strings.Contains(body, "No categories yet") || strings.Contains(body, "Create category") {
		t.Error("member should see the empty state without the admin action")
	}
	if body := adminClient(t, srv).get("/").Body.String(); !strings.Contains(body, `href="/settings/categories">Create category</a>`) {
		t.Error("admin should be offered to create the first category")
	}
}

func TestSettingsTabsMarkTheCurrentPage(t *testing.T) {
	srv := newTestServer(t)
	admin := adminClient(t, srv)
	cases := map[string]string{
		"/settings/users":      `href="/settings/users" aria-current="page"`,
		"/settings/categories": `href="/settings/categories" aria-current="page"`,
		"/settings/storage":    `href="/settings/storage" aria-current="page"`,
		"/settings/sync":       `href="/settings/sync" aria-current="page"`,
	}
	for path, want := range cases {
		body := admin.get(path).Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("%s: current tab not marked", path)
		}
		if strings.Count(body, `aria-current="page"`) != 1 {
			t.Errorf("%s: exactly one tab must be current", path)
		}
	}
}
