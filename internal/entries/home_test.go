package entries

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
)

func (f *fixture) tree() *categories.Tree {
	f.t.Helper()
	tree, err := f.cats.Tree(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return tree
}

// exec runs a statement that later tasks get proper actions for (verifying
// and pinning) or that stands for many visits.
func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) featured(subject authz.Subject, order FeaturedOrder, limit int) string {
	f.t.Helper()
	cards, err := f.svc.Featured(ctx, f.tree(), subject, order, limit)
	if err != nil {
		f.t.Fatal(err)
	}
	names := make([]string, 0, len(cards))
	for _, card := range cards {
		names = append(names, card.Title)
	}
	return strings.Join(names, ",")
}

func TestFeaturedShowsOnlyWhatIsPublishedAndPublic(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	staff := f.category(0, "Staff", store.CategoryRoles, store.RoleModerator)
	f.create(f.ulli, published(games, "Public", store.EntryPublic))
	f.create(f.ulli, published(games, "Unlisted", store.EntryUnlisted))
	f.create(f.ulli, published(games, "Private", store.EntryPrivate))
	draft := input(games, "Draft")
	draft.Visibility = store.EntryPublic
	f.create(f.ulli, draft)
	f.create(f.mona, published(staff, "Staff only", store.EntryPublic))

	for name, tc := range map[string]struct {
		subject authz.Subject
		want    string
	}{
		"visitor":   {f.anon, "Public"},
		"viewer":    {f.viewer, "Public"},
		"owner":     {f.ulli, "Public"}, // own drafts and private entries are not put forward
		"moderator": {f.mona, "Staff only,Public"},
		"admin":     {f.admin, "Staff only,Public"},
	} {
		if got := f.featured(tc.subject, Popular, 10); got != tc.want {
			t.Errorf("%s: featured = %q, want %q", name, got, tc.want)
		}
		if got := f.featured(tc.subject, Trending, 10); got != tc.want {
			t.Errorf("%s: trending = %q, want %q", name, got, tc.want)
		}
	}
}

func TestFeaturedRanking(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	ids := map[string]int64{}
	for _, title := range []string{"Old", "Seen", "Loaded", "Checked", "Fresh"} {
		ids[title] = f.create(f.ulli, published(games, title, store.EntryPublic))
		f.clock = f.clock.Add(1e9 * 3600)
	}
	// Nothing has been looked at: newest first.
	if got := f.featured(f.viewer, Popular, 10); got != "Fresh,Checked,Loaded,Seen,Old" {
		t.Errorf("without activity: %q", got)
	}
	// A download weighs three views; a verified entry gets half as much on top.
	f.exec("UPDATE entries SET views = 10 WHERE id = ?", ids["Seen"])                               // 10
	f.exec("UPDATE entries SET downloads = 4 WHERE id = ?", ids["Loaded"])                          // 12
	f.exec("UPDATE entries SET views = 9, verified_at = 1 WHERE id = ?", ids["Checked"])            // 13.5
	f.exec("UPDATE entries SET views = 2, pinned_at = 5, verified_at = 1 WHERE id = ?", ids["Old"]) // pinned
	if got := f.featured(f.viewer, Popular, 10); got != "Old,Checked,Loaded,Seen,Fresh" {
		t.Errorf("popular: %q", got)
	}
	// The latest pin leads.
	f.exec("UPDATE entries SET pinned_at = 9 WHERE id = ?", ids["Fresh"])
	if got := f.featured(f.viewer, Popular, 3); got != "Fresh,Old,Checked" {
		t.Errorf("two pins, limit 3: %q", got)
	}
	f.exec("UPDATE entries SET pinned_at = NULL")

	// Trending counts what happened lately, and a day half as much every
	// three days. Plain sums would rank Fresh (40) before Old (9) and
	// Loaded (8).
	day := func(ago int) string { return f.clock.UTC().AddDate(0, 0, -ago).Format(dayLayout) }
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 50, 0)", ids["Seen"], day(14)) // too old
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 40, 0)", ids["Fresh"], day(9)) // 40 / 8 = 5
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 0, 2)", ids["Loaded"], day(0)) // 6
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 2, 0)", ids["Loaded"], day(3)) // + 2 / 2 = 7
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 6, 0)", ids["Old"], day(3))    // 6 / 2 × 1.5 = 4.5
	// Checked and Seen had no visits lately: they follow by their all-time score.
	if got := f.featured(f.viewer, Trending, 10); got != "Loaded,Fresh,Old,Checked,Seen" {
		t.Errorf("trending: %q", got)
	}
	// Six days on everything counts a quarter, and Fresh's day is out of
	// reach: it falls behind what was looked at at all.
	now := f.clock
	f.clock = f.clock.AddDate(0, 0, 6)
	if got := f.featured(f.viewer, Trending, 10); got != "Loaded,Old,Checked,Seen,Fresh" {
		t.Errorf("trending six days later: %q", got)
	}
	// A day ahead of the clock (it was set back) counts like today, not more.
	f.clock = now.AddDate(0, 0, -1)
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 7, 0)", ids["Checked"], day(-3)) // 7 × 1.5 = 10.5
	f.exec("INSERT INTO entry_daily_stats (entry_id, day, views, downloads) VALUES (?, ?, 11, 0)", ids["Seen"], day(0))    // 11
	if got := f.featured(f.viewer, Trending, 2); got != "Seen,Checked" {
		t.Errorf("trending with a day ahead of the clock: %q", got)
	}
	f.clock = now
	cards, err := f.svc.Featured(ctx, f.tree(), f.viewer, Popular, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if card.Title == "Checked" && (!card.Verified || card.Pinned || card.Views != 9 || card.OwnerName != "ulli" || card.Category.Name != "Games" || card.Cover != nil) {
			t.Errorf("card = %+v", card)
		}
	}
}

func TestCardsCarryTheCover(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	minecraft := f.category(games, "Minecraft", store.CategoryInherit)
	media := f.category(0, "Media", store.CategoryInherit)

	with := func(category int64, title string, pictures ...string) int64 {
		in := published(category, title, store.EntryPublic)
		in.Images = pictures
		f.clock = f.clock.Add(1e9)
		return f.create(f.ulli, in)
	}
	farm := with(minecraft, "Farm", up.picture(f.ulli, 1600, 1000, "wide"), up.picture(f.ulli, 640, 640, "square"))
	with(minecraft, "Tower")
	castle := with(games, "Castle", up.picture(f.ulli, 800, 1200, "tall"))
	with(media, "Mix", up.picture(f.ulli, 500, 500, "cover"))
	hidden := input(minecraft, "Hidden draft")
	hidden.Images = []string{up.picture(f.ulli, 300, 200, "draft")}
	f.clock = f.clock.Add(1e9)
	f.create(f.ulli, hidden)

	cards, err := f.svc.Featured(ctx, f.tree(), f.viewer, Popular, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, card := range cards {
		got[card.Title] = "none"
		if card.Cover != nil {
			got[card.Title] = fmt.Sprintf("%dx%d of %d", card.Cover.Width, card.Cover.Height, card.Cover.EntryID)
		}
	}
	want := map[string]string{"Farm": fmt.Sprintf("1600x1000 of %d", farm), "Tower": "none", "Castle": fmt.Sprintf("800x1200 of %d", castle), "Mix": "500x500 of 4"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("covers of cards = %v, want %v", got, want)
	}

	covers := func(subject authz.Subject, category int64, limit int) string {
		list, err := f.svc.Covers(ctx, f.tree(), subject, f.node(category), limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range list {
			out = append(out, fmt.Sprintf("%dx%d", c.Width, c.Height))
		}
		return strings.Join(out, ",")
	}
	// Newest change first, the subtree included, only entries with a picture.
	if got := covers(f.viewer, games, 3); got != "800x1200,1600x1000" {
		t.Errorf("covers below Games for a viewer = %q", got)
	}
	if got := covers(f.viewer, minecraft, 3); got != "1600x1000" {
		t.Errorf("covers below Minecraft for a viewer = %q", got)
	}
	// The owner finds the draft listed there, so its picture shows for them.
	if got := covers(f.ulli, games, 2); got != "300x200,800x1200" {
		t.Errorf("covers below Games for the owner, limit 2 = %q", got)
	}
}

func TestCountsMatchTheListings(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	minecraft := f.category(games, "Minecraft", store.CategoryInherit)
	farms := f.category(minecraft, "Farms", store.CategoryInherit)
	staff := f.category(games, "Staff", store.CategoryRoles, store.RoleModerator)
	media := f.category(0, "Media", store.CategoryInherit)
	f.create(f.ulli, published(games, "A", store.EntryPublic))
	f.create(f.ulli, published(minecraft, "B", store.EntryPublic))
	f.create(f.ulli, published(farms, "C", store.EntryPublic))
	f.create(f.ulli, published(farms, "D", store.EntryPrivate))
	f.create(f.ulli, input(farms, "E"))
	f.create(f.olga, published(farms, "F", store.EntryUnlisted))
	f.create(f.mona, published(staff, "G", store.EntryPublic))

	for name, subject := range map[string]authz.Subject{"visitor": f.anon, "viewer": f.viewer, "ulli": f.ulli, "olga": f.olga, "mona": f.mona, "admin": f.admin} {
		tree := f.tree()
		counts, err := f.svc.CountByCategory(ctx, tree, subject)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []int64{games, minecraft, farms, staff, media} {
			node := tree.ByID(id)
			listed := 0
			if authz.CanSee(subject, node.Audience) {
				listed = f.list(subject, ListOptions{Category: node}).Total
			}
			if got := counts.Within(node); got != listed {
				t.Errorf("%s, %s: count %d, the category page lists %d", name, node.Name, got, listed)
			}
		}
	}
}

func TestRandomPicksFromWhatIsListed(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	minecraft := f.category(games, "Minecraft", store.CategoryInherit)
	media := f.category(0, "Media", store.CategoryInherit)
	a := f.create(f.ulli, published(games, "A", store.EntryPublic))
	b := f.create(f.ulli, published(minecraft, "B", store.EntryPublic))
	draft := f.create(f.ulli, input(minecraft, "Draft"))
	f.create(f.olga, published(media, "Elsewhere", store.EntryPublic))

	picks := func(subject authz.Subject, category int64) map[int64]bool {
		seen := map[int64]bool{}
		for range 60 {
			id, err := f.svc.Random(ctx, f.tree(), subject, f.node(category))
			if err != nil {
				t.Fatal(err)
			}
			seen[id] = true
		}
		return seen
	}
	if got := picks(f.viewer, games); len(got) != 2 || !got[a] || !got[b] {
		t.Errorf("viewer below Games: %v, want entries %d and %d", got, a, b)
	}
	if got := picks(f.viewer, minecraft); len(got) != 1 || !got[b] {
		t.Errorf("viewer below Minecraft: %v, want only %d", got, b)
	}
	if got := picks(f.ulli, minecraft); len(got) != 2 || !got[draft] {
		t.Errorf("owner below Minecraft: %v, want the draft among them", got)
	}
	empty := f.category(0, "Empty", store.CategoryInherit)
	if _, err := f.svc.Random(ctx, f.tree(), f.viewer, f.node(empty)); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty category: %v, want ErrNotFound", err)
	}
}

func TestCountView(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, published(games, "Farm", store.EntryPublic))
	before := f.get(f.ulli, id).UpdatedAt
	f.clock = f.clock.Add(1e9 * 60)
	for range 3 {
		if err := f.svc.CountView(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	f.clock = f.clock.AddDate(0, 0, 1)
	if err := f.svc.CountView(ctx, id); err != nil {
		t.Fatal(err)
	}
	entry := f.get(f.ulli, id)
	if entry.Views != 4 || entry.UpdatedAt != before {
		t.Errorf("views = %d (want 4), updated_at moved = %v", entry.Views, entry.UpdatedAt != before)
	}
	var days, total int
	if err := f.db.QueryRow("SELECT COUNT(*), SUM(views) FROM entry_daily_stats WHERE entry_id = ? AND downloads = 0", id).Scan(&days, &total); err != nil {
		t.Fatal(err)
	}
	if days != 2 || total != 4 {
		t.Errorf("%d days with %d views, want 2 days with 4", days, total)
	}
	// An entry that has gone meanwhile is simply not counted.
	if err := f.svc.CountView(ctx, 9999); err != nil {
		t.Errorf("view of a missing entry: %v", err)
	}
	if err := f.db.QueryRow("SELECT COUNT(*) FROM entry_daily_stats").Scan(&days); err != nil || days != 2 {
		t.Errorf("rows in the statistics = %d (%v), want 2", days, err)
	}
}
