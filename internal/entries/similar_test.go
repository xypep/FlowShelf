package entries

import (
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

// tagged is a published, public entry with tags. It is the admin's, who
// may file in every category.
func (f *fixture) tagged(category int64, title, tags string) int64 {
	f.t.Helper()
	in := published(category, title, store.EntryPublic)
	in.Tags = tags
	return f.create(f.admin, in)
}

// similar lists the titles of what resembles an entry, closest first,
// the way the entry page asks for it.
func (f *fixture) similar(subject authz.Subject, id int64, limit int) string {
	f.t.Helper()
	entry := f.get(f.admin, id)
	listing := f.list(subject, ListOptions{SimilarTo: &entry, State: StatePublic, PerPage: limit})
	var titles []string
	for _, item := range listing.Items {
		titles = append(titles, item.Title)
	}
	return strings.Join(titles, ", ")
}

func (f *fixture) views(id int64, n int) {
	f.t.Helper()
	f.exec(`UPDATE entries SET views = ? WHERE id = ?`, n, id)
}

func TestSimilarEntriesRankByCategoryAndSharedTags(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	farms := f.category(games, "Farms", store.CategoryInherit)
	auto := f.category(farms, "Automatic", store.CategoryInherit)
	builds := f.category(games, "Builds", store.CategoryInherit)
	music := f.category(0, "Music", store.CategoryInherit)

	iron := f.tagged(farms, "Iron farm", "iron, farm, redstone")
	// Same category and tags in common: the more tags, the closer.
	f.tagged(farms, "Gold farm", "farm, redstone")
	f.tagged(farms, "Wheat farm", "farm")
	// Same category, nothing else in common: popularity decides among them.
	f.views(f.tagged(farms, "Kelp farm", "kelp"), 10)
	f.views(f.tagged(farms, "Cactus farm", ""), 500)
	// Below the category counts as the same.
	f.tagged(auto, "Auto smelter", "iron")
	// Elsewhere: only shared tags bring an entry in.
	f.tagged(builds, "Iron golem statue", "iron, redstone, farm")
	f.tagged(builds, "Redstone door", "redstone, iron")
	f.tagged(music, "Iron song", "iron")
	f.views(f.tagged(builds, "Castle", "stone"), 9000)
	game := f.tagged(games, "A game", "") // the category above is not "the same"
	f.views(game, 9000)

	// 3 tags elsewhere (6) · category + 2 tags (7) · category + 1 tag (5) ·
	// 2 tags elsewhere (4) · category alone (3) · 1 tag elsewhere (2).
	want := "Gold farm, Iron golem statue, Auto smelter, Wheat farm, Redstone door, Cactus farm, Kelp farm, Iron song"
	if got := f.similar(f.anon, iron, 20); got != want {
		t.Errorf("similar to the iron farm:\n got %s\nwant %s", got, want)
	}
	// The page shows the closest few.
	if got := f.similar(f.viewer, iron, 4); got != "Gold farm, Iron golem statue, Auto smelter, Wheat farm" {
		t.Errorf("the closest four = %q", got)
	}
	// Likeness counts both ways, but the category only downwards: from
	// the entry above, everything below is "the same".
	if got := f.similar(f.anon, game, 3); got != "Castle, Cactus farm, Kelp farm" {
		t.Errorf("similar to the entry of the category above = %q", got)
	}
	// Nothing in common with anything: nothing beside it.
	alone := f.tagged(f.category(0, "Tools", store.CategoryInherit), "Hammer", "steel")
	if got := f.similar(f.anon, alone, 4); got != "" {
		t.Errorf("similar to an entry alone = %q", got)
	}
	// Equal likeness and popularity: a verified entry first, then the newer one.
	twins := f.category(0, "Twins", store.CategoryInherit)
	first := f.tagged(twins, "First", "")
	f.tagged(twins, "Second", "")
	third := f.tagged(twins, "Third", "")
	f.exec(`UPDATE entries SET published_at = id WHERE category_id = ?`, twins)
	if got := f.similar(f.anon, first, 4); got != "Third, Second" {
		t.Errorf("equal entries = %q", got)
	}
	if err := f.svc.SetVerified(ctx, f.mona, first, true); err != nil {
		t.Fatal(err)
	}
	if got := f.similar(f.anon, third, 4); got != "First, Second" {
		t.Errorf("a verified entry among equals = %q", got)
	}
}

func TestSimilarEntriesFollowTheSightRules(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	family := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)
	secretShelf := f.category(games, "Staff picks", store.CategoryRoles, store.RoleCustom1)

	iron := f.tagged(games, "Iron farm", "iron")
	f.tagged(games, "Gold farm", "iron")
	// Never beside it, however alike: what is not public, a draft, what a
	// moderator hid.
	for title, visibility := range map[string]store.EntryVisibility{"Private farm": store.EntryPrivate, "Unlisted farm": store.EntryUnlisted} {
		in := published(games, title, visibility)
		in.Tags = "iron"
		f.create(f.ulli, in)
	}
	sketch := input(games, "Draft farm")
	sketch.Visibility, sketch.Tags = store.EntryPublic, "iron"
	f.create(f.ulli, sketch)
	f.hide(f.mona, f.tagged(games, "Hidden farm", "iron"), true)
	// Only for those who may see the category.
	f.tagged(family, "Family iron", "iron")
	f.tagged(secretShelf, "Staff iron", "")

	for name, c := range map[string]struct {
		subject authz.Subject
		want    string
	}{
		"a visitor":   {f.anon, "Gold farm"},
		"a viewer":    {f.viewer, "Gold farm"},
		"an uploader": {f.ulli, "Gold farm"},
		"a moderator": {f.mona, "Gold farm"},
		"the family":  {f.family, "Gold farm, Staff iron, Family iron"},
		"an admin":    {f.admin, "Gold farm, Staff iron, Family iron"},
	} {
		if got := f.similar(c.subject, iron, 10); got != c.want {
			t.Errorf("%s: similar = %q, want %q", name, got, c.want)
		}
	}
}
