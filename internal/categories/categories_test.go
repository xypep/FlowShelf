package categories

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

type fixture struct {
	t   *testing.T
	svc *Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{t: t, svc: NewService(testutil.NewDB(t))}
}

// add creates a category below parent (0 = top level) and returns its ID.
func (f *fixture) add(parent int64, name string) int64 {
	f.t.Helper()
	return f.addWith(parent, name, store.CategoryInherit)
}

func (f *fixture) addWith(parent int64, name string, visibility store.CategoryVisibility, roles ...string) int64 {
	f.t.Helper()
	p := Params{Name: name, Visibility: visibility, Roles: roles}
	if parent != 0 {
		p.ParentID = &parent
	}
	c, err := f.svc.Create(context.Background(), p)
	if err != nil {
		f.t.Fatalf("create %q: %v", name, err)
	}
	return c.ID
}

func (f *fixture) tree() *Tree {
	f.t.Helper()
	tree, err := f.svc.Tree(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return tree
}

// outline renders the tree as "path(depth)" lines in display order.
func (f *fixture) outline() string {
	var lines []string
	f.tree().Walk(func(n *Node) { lines = append(lines, fmt.Sprintf("%s(%d)", n.Path, n.Depth)) })
	return strings.Join(lines, " ")
}

func fieldError(t *testing.T, err error, field string) string {
	t.Helper()
	var fields validation.Errors
	if !errors.As(err, &fields) {
		t.Fatalf("error = %v, want a validation error for %q", err, field)
	}
	if fields[field] == "" {
		t.Fatalf("no message for field %q in %v", field, fields)
	}
	return fields[field]
}

func ptr(id int64) *int64 { return &id }

// ---- Creating --------------------------------------------------------------

func TestCreateBuildsSlugPaths(t *testing.T) {
	f := newFixture(t)
	games := f.add(0, "Games")
	minecraft := f.add(games, "Minecraft")
	f.add(minecraft, "Schematics & Blueprints")
	f.add(0, "Bücher für Kinder")

	want := "games(0) games/minecraft(1) games/minecraft/schematics-blueprints(2) buecher-fuer-kinder(0)"
	if got := f.outline(); got != want {
		t.Errorf("tree = %s\nwant   %s", got, want)
	}
	node := f.tree().ByPath("games/minecraft/schematics-blueprints")
	if node == nil || node.Name != "Schematics & Blueprints" || node.URL() != "/c/games/minecraft/schematics-blueprints" {
		t.Fatalf("lookup by path failed: %+v", node)
	}
	if chain := node.Ancestors(); len(chain) != 2 || chain[0].Slug != "games" || chain[1].Slug != "minecraft" {
		t.Errorf("ancestors = %v", chain)
	}
}

func TestCreateAtAnyDepth(t *testing.T) {
	f := newFixture(t)
	parent := int64(0)
	for i := range 25 {
		parent = f.add(parent, fmt.Sprintf("Level %d", i))
	}
	node := f.tree().ByID(parent)
	if node.Depth != 24 || strings.Count(node.Path, "/") != 24 {
		t.Errorf("depth = %d, path = %s", node.Depth, node.Path)
	}
}

func TestCreateValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	games := f.add(0, "Games")

	cases := []struct {
		name  string
		p     Params
		field string
	}{
		{"empty name", Params{Name: "   ", Visibility: store.CategoryInherit}, "name"},
		{"name too long", Params{Name: strings.Repeat("x", NameMaxLen+1), Visibility: store.CategoryInherit}, "name"},
		{"description too long", Params{Name: "Ok", Description: strings.Repeat("x", DescriptionMaxLen+1), Visibility: store.CategoryInherit}, "description"},
		{"bad slug", Params{Name: "Ok", Slug: "Not A Slug!", Visibility: store.CategoryInherit}, "slug"},
		{"slug with slash", Params{Name: "Ok", Slug: "a/b", Visibility: store.CategoryInherit}, "slug"},
		{"name without usable letters", Params{Name: "日本語", Visibility: store.CategoryInherit}, "slug"},
		{"duplicate at top level", Params{Name: "Games", Visibility: store.CategoryInherit}, "slug"},
		{"duplicate via explicit slug", Params{Name: "Something else", Slug: "games", Visibility: store.CategoryInherit}, "slug"},
		{"unknown parent", Params{Name: "Ok", ParentID: ptr(9999), Visibility: store.CategoryInherit}, "parent"},
		{"unknown visibility", Params{Name: "Ok", Visibility: "everyone"}, "visibility"},
		{"limit without a number", Params{Name: "Ok", Visibility: store.CategoryInherit, UploadLimit: "big"}, "upload_limit"},
		{"limit with an unknown unit", Params{Name: "Ok", Visibility: store.CategoryInherit, UploadLimit: "5 XB"}, "upload_limit"},
		{"limit of zero", Params{Name: "Ok", Visibility: store.CategoryInherit, UploadLimit: "0 MB"}, "upload_limit"},
		{"limit beyond any disk", Params{Name: "Ok", Visibility: store.CategoryInherit, UploadLimit: "99999999 TB"}, "upload_limit"},
		{"file type with a slash", Params{Name: "Ok", Visibility: store.CategoryInherit, UploadTypes: "image/png"}, "upload_types"},
		{"file type with markup", Params{Name: "Ok", Visibility: store.CategoryInherit, UploadTypes: "zip, <b>"}, "upload_types"},
		{"roles without a role", Params{Name: "Ok", Visibility: store.CategoryRoles}, "roles"},
		{"unknown role", Params{Name: "Ok", Visibility: store.CategoryRoles, Roles: []string{"wizard"}}, "roles"},
		{"admin role listed", Params{Name: "Ok", Visibility: store.CategoryRoles, Roles: []string{store.RoleAdmin}}, "roles"},
	}
	for _, tc := range cases {
		_, err := f.svc.Create(ctx, tc.p)
		if err == nil {
			t.Errorf("%s: no error", tc.name)
			continue
		}
		fieldError(t, err, tc.field)
	}
	if f.tree().Len() != 1 {
		t.Errorf("invalid input created categories: %s", f.outline())
	}

	// The same slug is fine under a different parent.
	if _, err := f.svc.Create(ctx, Params{Name: "Games", ParentID: &games, Visibility: store.CategoryInherit}); err != nil {
		t.Errorf("same slug under another parent: %v", err)
	}
	// A name is tidied up, an explicit slug is respected.
	c, err := f.svc.Create(ctx, Params{Name: "  Board   games ", Slug: " Tabletop ", Visibility: store.CategoryInherit})
	if err != nil || c.Name != "Board games" || c.Path != "tabletop" {
		t.Errorf("created = %+v, err = %v", c, err)
	}
}

// ---- Order -----------------------------------------------------------------

func TestNewCategoriesGoLastAndCanBeShifted(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b, c := f.add(0, "A"), f.add(0, "B"), f.add(0, "C")
	f.add(b, "B1")
	b2 := f.add(b, "B2")

	if got := f.outline(); got != "a(0) b(0) b/b1(1) b/b2(1) c(0)" {
		t.Fatalf("initial order = %s", got)
	}
	steps := []struct {
		id        int64
		direction int
		want      string
	}{
		{c, -1, "a(0) c(0) b(0) b/b1(1) b/b2(1)"},
		{c, -1, "c(0) a(0) b(0) b/b1(1) b/b2(1)"},
		{c, -1, "c(0) a(0) b(0) b/b1(1) b/b2(1)"}, // already first
		{a, +1, "c(0) b(0) b/b1(1) b/b2(1) a(0)"},
		{a, +1, "c(0) b(0) b/b1(1) b/b2(1) a(0)"}, // already last
		{b2, -1, "c(0) b(0) b/b2(1) b/b1(1) a(0)"},
	}
	for i, step := range steps {
		if err := f.svc.Shift(ctx, step.id, step.direction); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := f.outline(); got != step.want {
			t.Fatalf("step %d: order = %s\nwant             %s", i, got, step.want)
		}
	}
	if err := f.svc.Shift(ctx, 9999, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("shift unknown = %v, want ErrNotFound", err)
	}
}

// ---- Moving and renaming ---------------------------------------------------

func TestMoveTakesTheSubtreeAlong(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	games := f.add(0, "Games")
	minecraft := f.add(games, "Minecraft")
	f.add(minecraft, "Schematics")
	farms := f.add(minecraft, "Farms")
	f.add(farms, "Iron")
	archive := f.add(0, "Archive")
	old := f.add(archive, "Old")

	// Deeper: games/minecraft → archive/old/minecraft
	if err := f.svc.Move(ctx, minecraft, &old); err != nil {
		t.Fatal(err)
	}
	want := "games(0) archive(0) archive/old(1) archive/old/minecraft(2) archive/old/minecraft/schematics(3) archive/old/minecraft/farms(3) archive/old/minecraft/farms/iron(4)"
	if got := f.outline(); got != want {
		t.Fatalf("after move down:\n got %s\nwant %s", got, want)
	}
	// Up to the top level.
	if err := f.svc.Move(ctx, farms, nil); err != nil {
		t.Fatal(err)
	}
	want = "games(0) archive(0) archive/old(1) archive/old/minecraft(2) archive/old/minecraft/schematics(3) farms(0) farms/iron(1)"
	if got := f.outline(); got != want {
		t.Fatalf("after move to top:\n got %s\nwant %s", got, want)
	}
	// Moving to where it already is changes nothing.
	if err := f.svc.Move(ctx, farms, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.outline(); got != want {
		t.Fatalf("no-op move changed the tree: %s", got)
	}
	if f.tree().ByPath("games/minecraft") != nil {
		t.Error("old path still resolves")
	}
}

func TestMoveCannotCreateACycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.add(0, "A")
	b := f.add(a, "B")
	c := f.add(b, "C")
	before := f.outline()

	for name, target := range map[string]int64{"into itself": a, "into a child": b, "into a grandchild": c} {
		if err := f.svc.Move(ctx, a, &target); !errors.Is(err, ErrCycle) {
			t.Errorf("move %s = %v, want ErrCycle", name, err)
		}
	}
	if got := f.outline(); got != before {
		t.Errorf("refused move changed the tree: %s", got)
	}
}

func TestMoveRefusesAddressCollision(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.add(0, "A")
	f.add(a, "Shared")
	shared := f.add(0, "Shared")
	before := f.outline()

	err := f.svc.Move(ctx, shared, &a)
	fieldError(t, err, "slug")
	if got := f.outline(); got != before {
		t.Errorf("refused move changed the tree: %s", got)
	}
	if err := f.svc.Move(ctx, 9999, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("move unknown = %v", err)
	}
	if err := f.svc.Move(ctx, shared, ptr(9999)); err == nil {
		t.Error("move below an unknown parent succeeded")
	}
}

func TestSlugChangeRewritesSubtreePathsOnly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.add(0, "Art")
	f.add(a, "Pixel")
	f.add(0, "Artwork") // shares the prefix "art" but is not below it
	artists := f.add(0, "Art-ists")

	if err := f.svc.Update(ctx, a, Params{Name: "Art", Slug: "pictures", Visibility: store.CategoryInherit}); err != nil {
		t.Fatal(err)
	}
	if got := f.outline(); got != "pictures(0) pictures/pixel(1) artwork(0) art-ists(0)" {
		t.Errorf("after slug change: %s", got)
	}
	// Renaming to an address in use is refused.
	err := f.svc.Update(ctx, artists, Params{Name: "Artists", Slug: "artwork", Visibility: store.CategoryInherit})
	fieldError(t, err, "slug")
	// Keeping its own slug is not a collision.
	if err := f.svc.Update(ctx, artists, Params{Name: "Artists", Slug: "art-ists", Description: "People", Visibility: store.CategoryMembers}); err != nil {
		t.Fatal(err)
	}
	node := f.tree().ByID(artists)
	if node.Name != "Artists" || node.Description != "People" || node.Visibility != store.CategoryMembers {
		t.Errorf("update not stored: %+v", node.Category)
	}
	if err := f.svc.Update(ctx, 9999, Params{Name: "X", Visibility: store.CategoryInherit}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update unknown = %v", err)
	}
}

func TestMovedCategoryGoesToTheEndOfItsNewSiblings(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.add(0, "A")
	f.add(a, "A1")
	f.add(a, "A2")
	z := f.add(0, "Z")
	if err := f.svc.Move(ctx, z, &a); err != nil {
		t.Fatal(err)
	}
	if got := f.outline(); got != "a(0) a/a1(1) a/a2(1) a/z(1)" {
		t.Errorf("order = %s", got)
	}
}

// ---- Deleting --------------------------------------------------------------

func TestDeleteProtectsContent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	games := f.add(0, "Games")
	minecraft := f.add(games, "Minecraft")
	family := f.addWith(0, "Family", store.CategoryRoles, store.RoleCustom1)

	if err := f.svc.Delete(ctx, games); !errors.Is(err, ErrHasChildren) {
		t.Fatalf("delete with subcategory = %v, want ErrHasChildren", err)
	}
	if f.tree().Len() != 3 {
		t.Fatal("refused delete removed something")
	}
	if err := f.svc.Delete(ctx, minecraft); err != nil {
		t.Fatalf("delete leaf: %v", err)
	}
	if err := f.svc.Delete(ctx, games); err != nil {
		t.Fatalf("delete emptied parent: %v", err)
	}
	// A category with a role rule deletes cleanly (its role rows go with it).
	if err := f.svc.Delete(ctx, family); err != nil {
		t.Fatalf("delete category with roles: %v", err)
	}
	if f.tree().Len() != 0 {
		t.Errorf("tree not empty: %s", f.outline())
	}
	if err := f.svc.Delete(ctx, games); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice = %v, want ErrNotFound", err)
	}
}

// Whatever is filed in a category references it. The service must refuse to
// delete such a category instead of taking the content with it. (Entries
// arrive later; a stand-in table with the same kind of reference proves the
// mechanism.)
func TestDeleteRefusesWhileSomethingIsFiledInTheCategory(t *testing.T) {
	conn := testutil.NewDB(t)
	svc := NewService(conn)
	ctx := context.Background()
	c, err := svc.Create(ctx, Params{Name: "Games", Visibility: store.CategoryInherit})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`CREATE TABLE filed_items (id INTEGER PRIMARY KEY, category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE RESTRICT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO filed_items (category_id) VALUES (?)`, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, c.ID); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("delete = %v, want ErrNotEmpty", err)
	}
	tree, _ := svc.Tree(ctx)
	if tree.ByID(c.ID) == nil {
		t.Fatal("category was deleted although something is filed in it")
	}
	var items int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM filed_items`).Scan(&items); err != nil || items != 1 {
		t.Fatalf("filed item lost: count = %d, err = %v", items, err)
	}
	// Once it is empty, deleting works.
	if _, err := conn.Exec(`DELETE FROM filed_items`); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, c.ID); err != nil {
		t.Fatalf("delete emptied category: %v", err)
	}
}

// ---- Visibility inheritance ------------------------------------------------

func subjects() map[string]authz.Subject {
	return map[string]authz.Subject{
		"anonymous": {},
		"viewer":    {UserID: 1, RoleKey: store.RoleViewer, Level: authz.Viewer},
		"family":    {UserID: 2, RoleKey: store.RoleCustom1, Level: authz.Viewer},
		"friends":   {UserID: 3, RoleKey: store.RoleCustom2, Level: authz.Viewer},
		"moderator": {UserID: 4, RoleKey: store.RoleModerator, Level: authz.Moderator},
		"admin":     {UserID: 5, RoleKey: store.RoleAdmin, Level: authz.Admin},
	}
}

func TestVisibilityIsInheritedAndTheStricterRuleWins(t *testing.T) {
	f := newFixture(t)
	// games (inherit)
	//   minecraft (inherit)
	//   beta (members)
	//     leaks (inherit)            → members, inherited
	// media (roles: family, friends)
	//   series (inherit)             → family, friends
	//   kids (roles: family)         → family
	//     cartoons (members)         → still family: a child cannot loosen
	//   mods-only (roles: moderator) → nobody but admins (no role in both lists)
	games := f.add(0, "Games")
	f.add(games, "Minecraft")
	beta := f.addWith(games, "Beta", store.CategoryMembers)
	f.add(beta, "Leaks")
	media := f.addWith(0, "Media", store.CategoryRoles, store.RoleCustom1, store.RoleCustom2)
	f.add(media, "Series")
	kids := f.addWith(media, "Kids", store.CategoryRoles, store.RoleCustom1)
	f.addWith(kids, "Cartoons", store.CategoryMembers)
	f.addWith(media, "Mods only", store.CategoryRoles, store.RoleModerator)

	want := map[string]string{ // path → who may see it (besides admin)
		"games":               "anonymous viewer family friends moderator",
		"games/minecraft":     "anonymous viewer family friends moderator",
		"games/beta":          "viewer family friends moderator",
		"games/beta/leaks":    "viewer family friends moderator",
		"media":               "family friends",
		"media/series":        "family friends",
		"media/kids":          "family",
		"media/kids/cartoons": "family",
		"media/mods-only":     "",
	}
	tree := f.tree()
	if tree.Len() != len(want) {
		t.Fatalf("tree has %d categories, want %d: %s", tree.Len(), len(want), f.outline())
	}
	for path, allowed := range want {
		node := tree.ByPath(path)
		if node == nil {
			t.Fatalf("%s missing", path)
		}
		for name, subject := range subjects() {
			expect := name == "admin" || strings.Contains(" "+allowed+" ", " "+name+" ")
			if got := authz.CanSee(subject, node.Audience); got != expect {
				t.Errorf("%s: visible to %s = %v, want %v", path, name, got, expect)
			}
		}
	}
}

func TestVisibilityFollowsAMove(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	open := f.add(0, "Open")
	photos := f.add(open, "Photos")
	f.add(photos, "2025")
	private := f.addWith(0, "Private", store.CategoryRoles, store.RoleCustom1)
	viewer := subjects()["viewer"]
	anon := subjects()["anonymous"]

	if !authz.CanSee(anon, f.tree().ByPath("open/photos/2025").Audience) {
		t.Fatal("category below an open parent should be public")
	}
	if err := f.svc.Move(ctx, photos, &private); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"private/photos", "private/photos/2025"} {
		node := f.tree().ByPath(path)
		if authz.CanSee(viewer, node.Audience) || authz.CanSee(anon, node.Audience) {
			t.Errorf("%s is visible outside the role after moving below a restricted parent", path)
		}
		if !authz.CanSee(subjects()["family"], node.Audience) {
			t.Errorf("%s is hidden from the allowed role", path)
		}
	}
	// Loosening the parent opens the subtree again.
	if err := f.svc.Update(ctx, private, Params{Name: "Private", Slug: "private", Visibility: store.CategoryInherit}); err != nil {
		t.Fatal(err)
	}
	node := f.tree().ByPath("private/photos/2025")
	if !authz.CanSee(anon, node.Audience) {
		t.Error("subtree stayed restricted after the parent rule was removed")
	}
	if got := f.tree().ByID(private).Roles; len(got) != 0 {
		t.Errorf("role list kept after switching away from roles: %v", got)
	}
}

func TestVisibleFiltersForListsAndSearch(t *testing.T) {
	f := newFixture(t)
	games := f.add(0, "Games")
	f.addWith(games, "Beta", store.CategoryMembers)
	media := f.addWith(0, "Media", store.CategoryRoles, store.RoleCustom1)
	f.add(media, "Series")
	tree := f.tree()

	count := func(name string) int { return len(tree.VisibleIDs(subjects()[name])) }
	for name, want := range map[string]int{"anonymous": 1, "viewer": 2, "family": 4, "moderator": 2, "admin": 4} {
		if got := count(name); got != want {
			t.Errorf("%s sees %d categories, want %d", name, got, want)
		}
	}
	roots := Visible(tree.Roots(), subjects()["viewer"])
	if len(roots) != 1 || roots[0].Slug != "games" {
		t.Errorf("viewer's top level = %v", roots)
	}
	if children := Visible(tree.ByID(games).Children, subjects()["anonymous"]); len(children) != 0 {
		t.Errorf("anonymous sees members-only subcategory: %v", children)
	}
}

// ---- Slugs -----------------------------------------------------------------

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Minecraft":               "minecraft",
		"Schematics & Blueprints": "schematics-blueprints",
		"  3D   Models  ":         "3d-models",
		"Bücher für Kinder":       "buecher-fuer-kinder",
		"Straße":                  "strasse",
		"Café Crème":              "cafe-creme",
		"C++ / C#":                "c-c",
		"---":                     "",
		"日本語":                     "",
		"Tokyo 東京 2024":           "tokyo-2024",
		"UPPER_case.name":         "upper-case-name",
		strings.Repeat("ab ", 40): strings.TrimRight(strings.Repeat("ab-", 22)[:SlugMaxLen], "-"),
	}
	for in, want := range cases {
		got := Slugify(in)
		if got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
		if got != "" && !ValidSlug(got) {
			t.Errorf("Slugify(%q) = %q is not a valid slug", in, got)
		}
	}
}

func TestValidSlug(t *testing.T) {
	for slug, want := range map[string]bool{
		"a": true, "games": true, "3d-models": true, "a-b-c": true,
		"": false, "-a": false, "a-": false, "a--b": false, "Games": false, "a b": false,
		"a/b": false, "a_b": false, "ä": false, "a%": false,
		strings.Repeat("a", SlugMaxLen):   true,
		strings.Repeat("a", SlugMaxLen+1): false,
	} {
		if got := ValidSlug(slug); got != want {
			t.Errorf("ValidSlug(%q) = %v, want %v", slug, got, want)
		}
	}
}

// ---- Upload rules ------------------------------------------------------------

func (f *fixture) setRules(id int64, limit, types string) {
	f.t.Helper()
	p := f.tree().ByID(id).Params()
	p.UploadLimit, p.UploadTypes = limit, types
	if err := f.svc.Update(context.Background(), id, p); err != nil {
		f.t.Fatalf("set rules of %d: %v", id, err)
	}
}

func TestUploadRulesAreStoredNormalised(t *testing.T) {
	f := newFixture(t)
	games := f.add(0, "Games")
	f.setRules(games, " 1.5 gb ", "ZIP, .png  *.Tar.Gz zip")
	node := f.tree().ByID(games)
	if node.UploadMaxBytes == nil || *node.UploadMaxBytes != 3<<29 {
		t.Errorf("limit = %v, want %d", node.UploadMaxBytes, 3<<29)
	}
	if node.UploadTypes != "zip, png, tar.gz" {
		t.Errorf("types = %q", node.UploadTypes)
	}
	if p := node.Params(); p.UploadLimit != "1.5 GB" || p.UploadTypes != "zip, png, tar.gz" {
		t.Errorf("params = %q / %q", p.UploadLimit, p.UploadTypes)
	}

	f.setRules(games, "", "")
	node = f.tree().ByID(games)
	if node.UploadMaxBytes != nil || node.UploadTypes != "" {
		t.Errorf("cleared rules = %v / %q", node.UploadMaxBytes, node.UploadTypes)
	}
}

func TestUploadRulesComeFromTheNearestCategoryThatHasThem(t *testing.T) {
	f := newFixture(t)
	instance := limits.Rules{MaxBytes: 5 << 30, Types: limits.Types{"zip", "png", "mp4"}}
	games := f.add(0, "Games")
	minecraft := f.add(games, "Minecraft")
	maps := f.add(minecraft, "Maps")
	series := f.add(0, "Series")

	rules := func(id int64) string {
		r := f.tree().ByID(id).UploadRules(instance)
		return fmt.Sprintf("%s [%s]", limits.FormatBytes(r.MaxBytes), r.Types)
	}
	for _, id := range []int64{games, minecraft, maps, series} {
		if got := rules(id); got != "5 GB [zip, png, mp4]" {
			t.Errorf("without own rules: %s", got)
		}
	}

	// A limit on Games reaches everything below it, and nothing beside it.
	f.setRules(games, "500 MB", "")
	// Minecraft narrows the types but keeps the limit from above.
	f.setRules(minecraft, "", "zip, schematic")
	// Maps may be larger than both its ancestors and the instance.
	f.setRules(maps, "20 GB", "")
	for id, want := range map[int64]string{
		games:     "500 MB [zip, png, mp4]",
		minecraft: "500 MB [zip, schematic]",
		maps:      "20 GB [zip, schematic]",
		series:    "5 GB [zip, png, mp4]",
	} {
		if got := rules(id); got != want {
			t.Errorf("category %d: %s, want %s", id, got, want)
		}
	}

	// Rules travel with a move: Maps keeps its own limit and now takes the
	// types of its new place.
	if err := f.svc.Move(context.Background(), maps, &series); err != nil {
		t.Fatal(err)
	}
	if got := rules(maps); got != "20 GB [zip, png, mp4]" {
		t.Errorf("after the move: %s", got)
	}
	// Without instance types, a category without a list allows everything.
	if r := f.tree().ByID(series).UploadRules(limits.Rules{MaxBytes: 1 << 20}); len(r.Types) != 0 || r.MaxBytes != 1<<20 {
		t.Errorf("open instance: %+v", r)
	}
}

func TestMoveAndShiftKeepUploadRules(t *testing.T) {
	f := newFixture(t)
	games := f.add(0, "Games")
	other := f.add(0, "Other")
	f.setRules(games, "750 MB", "zip")
	if err := f.svc.Move(context.Background(), games, &other); err != nil {
		t.Fatal(err)
	}
	node := f.tree().ByID(games)
	if node.UploadMaxBytes == nil || *node.UploadMaxBytes != 750<<20 || node.UploadTypes != "zip" {
		t.Errorf("after move: %v / %q", node.UploadMaxBytes, node.UploadTypes)
	}
}
