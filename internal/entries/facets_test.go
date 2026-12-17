package entries

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/store"
)

func TestListSorts(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	add := func(in Input, views, downloads int, verified bool) int64 {
		f.clock = f.clock.Add(time.Hour)
		id := f.create(f.ulli, in)
		f.exec("UPDATE entries SET views = ?, downloads = ? WHERE id = ?", views, downloads, id)
		if verified {
			f.exec("UPDATE entries SET verified_at = 1 WHERE id = ?", id)
		}
		return id
	}
	add(published(games, "Old favourite", store.EntryPublic), 100, 2, false) // score 106
	add(published(games, "Downloaded", store.EntryPublic), 10, 40, false)    // score 130
	add(published(games, "Confirmed", store.EntryPublic), 80, 0, true)       // score 120
	add(published(games, "Fresh", store.EntryPublic), 0, 0, false)           // score 0
	draft := input(games, "Own draft")
	draft.Visibility = store.EntryPublic
	add(draft, 0, 0, false)
	// Editing an old entry moves it up in the default order only.
	f.clock = f.clock.Add(time.Hour)
	f.exec("UPDATE entries SET updated_at = ? WHERE title = 'Old favourite'", f.clock.Unix())

	for name, tc := range map[string]struct {
		subject authz.Subject
		sort    Sort
		want    string
	}{
		"default: latest change first":      {f.viewer, SortDefault, "Old favourite,Fresh,Confirmed,Downloaded"},
		"popular: views, downloads, bonus":  {f.viewer, SortPopular, "Downloaded,Confirmed,Old favourite,Fresh"},
		"newest: publication, not edits":    {f.viewer, SortNewest, "Fresh,Confirmed,Downloaded,Old favourite"},
		"downloads":                         {f.viewer, SortDownloads, "Downloaded,Old favourite,Fresh,Confirmed"},
		"an unknown order is the default":   {f.viewer, Sort("id; DROP TABLE entries"), "Old favourite,Fresh,Confirmed,Downloaded"},
		"own drafts are ranked like others": {f.ulli, SortNewest, "Own draft,Fresh,Confirmed,Downloaded,Old favourite"},
	} {
		if got := titles(f.list(tc.subject, ListOptions{Category: f.node(games), Sort: tc.sort})); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// The order holds across pages: nothing is skipped or shown twice.
	var paged []string
	for page := 1; page <= 2; page++ {
		paged = append(paged, titles(f.list(f.viewer, ListOptions{Category: f.node(games), Sort: SortPopular, Page: page, PerPage: 2})))
	}
	if got := strings.Join(paged, "|"); got != "Downloaded,Confirmed|Old favourite,Fresh" {
		t.Errorf("popular in pages = %q", got)
	}
}

func TestListSearchKeepsItsOrderUnlessAsked(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	weak := published(games, "Storage hall", store.EntryPublic)
	weak.Description = "Next to the iron farm."
	weakID := f.create(f.ulli, weak)
	f.clock = f.clock.Add(time.Hour)
	f.create(f.ulli, published(games, "Iron farm", store.EntryPublic))
	f.create(f.ulli, published(games, "Castle", store.EntryPublic))
	f.exec("UPDATE entries SET views = 500 WHERE id = ?", weakID)

	in := ListOptions{Category: f.node(games), Query: "iron farm"}
	if got := titles(f.list(f.viewer, in)); got != "Iron farm,Storage hall" {
		t.Errorf("search = %q, want the best hit first", got)
	}
	in.Sort = SortPopular
	if got := titles(f.list(f.viewer, in)); got != "Storage hall,Iron farm" {
		t.Errorf("search by popularity = %q", got)
	}
}

func TestListNarrowsByVerifiedAndTags(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	farms := f.category(games, "Farms", store.CategoryInherit)
	other := f.category(0, "Other", store.CategoryInherit)
	add := func(category int64, title, tags string, verified bool) {
		in := published(category, title, store.EntryPublic)
		in.Tags = tags
		f.clock = f.clock.Add(time.Minute)
		id := f.create(f.ulli, in)
		if verified {
			f.exec("UPDATE entries SET verified_at = 1 WHERE id = ?", id)
		}
	}
	add(games, "A", "iron, farm", true)
	add(farms, "B", "iron, farm, compact", false)
	add(farms, "C", "farm", true)
	add(games, "D", "", false)
	add(other, "E", "iron, farm", true)
	private := input(games, "P")
	private.Tags = "iron, farm"
	f.create(f.olga, private)

	root := f.node(games)
	for name, tc := range map[string]struct {
		opts ListOptions
		want string
	}{
		"verified only":               {ListOptions{VerifiedOnly: true}, "C,A"},
		"one tag":                     {ListOptions{Tags: []string{"farm"}}, "C,B,A"},
		"every tag must be there":     {ListOptions{Tags: []string{"farm", "iron"}}, "B,A"},
		"tags and verified":           {ListOptions{Tags: []string{"iron"}, VerifiedOnly: true}, "A"},
		"three tags":                  {ListOptions{Tags: []string{"farm", "iron", "compact"}}, "B"},
		"a tag nobody uses":           {ListOptions{Tags: []string{"nope"}}, ""},
		"a tag is a value, not SQL":   {ListOptions{Tags: []string{"x' OR '1'='1"}}, ""},
		"tag together with a search":  {ListOptions{Tags: []string{"compact"}, Query: "b"}, "B"},
		"nothing narrows: everything": {ListOptions{}, "D,C,B,A"},
	} {
		tc.opts.Category = root
		if got := titles(f.list(f.viewer, tc.opts)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// Someone else's private entry stays out however the listing is narrowed.
	if got := titles(f.list(f.ulli, ListOptions{Category: root, Tags: []string{"iron"}})); strings.Contains(got, "P") {
		t.Errorf("a tag filter lists a foreign private entry: %q", got)
	}
	if got := titles(f.list(f.olga, ListOptions{Category: root, Tags: []string{"iron"}})); got != "P,B,A" {
		t.Errorf("the owner's own private entry: %q", got)
	}
}

func TestListCarriesWhatCardsShow(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	with := published(games, "With cover", store.EntryPublic)
	with.Images = []string{up.picture(f.ulli, 1600, 1000, "first"), up.picture(f.ulli, 640, 640, "second")}
	id := f.create(f.ulli, with)
	f.create(f.ulli, published(games, "Plain", store.EntryPublic))
	f.exec("UPDATE entries SET views = 7, downloads = 3, verified_at = 1 WHERE id = ?", id)

	got := map[string]string{}
	for _, item := range f.list(f.viewer, ListOptions{Category: f.node(games)}).Items {
		cover := "no cover"
		if item.Cover != nil {
			cover = fmt.Sprintf("%dx%d of %d", item.Cover.Width, item.Cover.Height, item.Cover.EntryID)
		}
		got[item.Title] = fmt.Sprintf("%d views, %d downloads, verified %v, %s", item.Views, item.Downloads, item.Verified, cover)
	}
	want := map[string]string{
		"With cover": fmt.Sprintf("7 views, 3 downloads, verified true, 1600x1000 of %d", id),
		"Plain":      "0 views, 0 downloads, verified false, no cover",
	}
	for title, line := range want {
		if got[title] != line {
			t.Errorf("%s: %q, want %q", title, got[title], line)
		}
	}
}

func TestFacetsCountWhatIsListed(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	farms := f.category(games, "Farms", store.CategoryInherit)
	staff := f.category(games, "Staff", store.CategoryRoles, store.RoleModerator)
	other := f.category(0, "Other", store.CategoryInherit)
	version := f.define(games, "Version", store.FieldSelect, false, "1.20", "1.21", "1.22")
	mods := f.define(games, "Mods", store.FieldMultiSelect, false, "Fabric", "Forge")
	option := func(field fields.Field, label string) string {
		for _, o := range field.Options {
			if o.Label == label {
				return fmt.Sprint(o.ID)
			}
		}
		t.Fatalf("no option %q", label)
		return ""
	}
	add := func(subject authz.Subject, in Input, tags string, verified bool, form url.Values) {
		in.Tags, in.Form = tags, form
		entry := f.create(subject, in)
		if verified {
			f.exec("UPDATE entries SET verified_at = 1 WHERE id = ?", entry)
		}
	}
	v120, v121 := option(version, "1.20"), option(version, "1.21")
	fabric, forge := option(mods, "Fabric"), option(mods, "Forge")
	add(f.ulli, published(games, "A", store.EntryPublic), "iron, farm", true,
		url.Values{version.InputName(): {v121}, mods.InputName(): {fabric, forge}})
	add(f.ulli, published(farms, "B", store.EntryPublic), "farm", false,
		url.Values{version.InputName(): {v121}, mods.InputName(): {fabric}})
	add(f.ulli, published(farms, "C", store.EntryPublic), "farm, compact", true, url.Values{version.InputName(): {v120}})
	add(f.ulli, input(games, "Ulli's draft"), "secret-tag, farm", false, url.Values{version.InputName(): {v120}})
	add(f.mona, published(staff, "Staff", store.EntryPublic), "staff-tag", true, url.Values{version.InputName(): {v120}})
	add(f.ulli, published(other, "Elsewhere", store.EntryPublic), "farm, elsewhere", true, url.Values{})

	describe := func(subject authz.Subject, root int64, tagLimit int) string {
		facets, err := f.svc.Facets(ctx, f.tree(), subject, f.node(root), tagLimit)
		if err != nil {
			t.Fatal(err)
		}
		var options []string
		for _, field := range []fields.Field{version, mods} {
			for _, o := range field.Options {
				if n, ok := facets.Options[o.ID]; ok {
					options = append(options, fmt.Sprintf("%s=%d", o.Label, n))
				}
			}
		}
		sort.Strings(options)
		var tags []string
		for _, tag := range facets.Tags {
			tags = append(tags, fmt.Sprintf("%s=%d", tag.Name, tag.Entries))
		}
		return fmt.Sprintf("verified %d; %s; %s", facets.Verified, strings.Join(options, " "), strings.Join(tags, " "))
	}
	for name, tc := range map[string]struct {
		subject authz.Subject
		root    int64
		limit   int
		want    string
	}{
		"visitor":             {f.anon, games, 10, "verified 2; 1.20=1 1.21=2 Fabric=2 Forge=1; farm=3 compact=1 iron=1"},
		"owner counts drafts": {f.ulli, games, 10, "verified 2; 1.20=2 1.21=2 Fabric=2 Forge=1; farm=4 compact=1 iron=1 secret-tag=1"},
		"staff category":      {f.mona, games, 10, "verified 3; 1.20=2 1.21=2 Fabric=2 Forge=1; farm=3 compact=1 iron=1 staff-tag=1"},
		// Someone else's draft stays out of the numbers of staff (D-48).
		"only below the root": {f.anon, farms, 10, "verified 1; 1.20=1 1.21=1 Fabric=1; farm=2 compact=1"},
		"most used tags only": {f.anon, games, 1, "verified 2; 1.20=1 1.21=2 Fabric=2 Forge=1; farm=3"},
	} {
		if got := describe(tc.subject, tc.root, tc.limit); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
	// The numbers are those of the listing: a count never exceeds what a
	// filter for it would show.
	listing := f.list(f.anon, ListOptions{Category: f.node(games), Tags: []string{"farm"}})
	if listing.Total != 3 {
		t.Errorf("listing for the tag holds %d entries, the facet says 3", listing.Total)
	}
}
