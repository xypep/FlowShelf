package entries

import (
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/search"
	"github.com/xypep/flowshelf/internal/store"
)

func (f *fixture) search(subject authz.Subject, query string) string {
	f.t.Helper()
	return titles(f.list(subject, ListOptions{Query: query}))
}

func TestSearchCoversTitleDescriptionTagsAndAuthors(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)

	farm := published(games, "Compact iron farm", store.EntryPublic)
	farm.Description = "Produces **9,000 ingots** per hour.\n\nSee [the wiki](https://example.com/hidden-address)."
	farm.Tags = "redstone, 1.21"
	farm.OriginalAuthor = "Ilmango"
	f.create(f.ulli, farm)

	castle := published(games, "Castle schematic", store.EntryPublic)
	castle.Description = "A big castle with an iron gate."
	castle.Tags = "building"
	f.clock = f.clock.Add(time.Minute)
	f.create(f.olga, castle)

	cases := map[string]string{
		"compact":        "Compact iron farm",                  // title
		"ingots":         "Compact iron farm",                  // description, Markdown marks stripped
		"wiki":           "Compact iron farm",                  // link text
		"hidden-address": "",                                   // link targets are not indexed
		"redstone":       "Compact iron farm",                  // tag
		"1.21":           "Compact iron farm",                  // tag with a dot
		"ilmango":        "Compact iron farm",                  // original author
		"ulli":           "Compact iron farm",                  // owner
		"olga":           "Castle schematic",                   // owner
		"iron":           "Compact iron farm,Castle schematic", // title hit before description hit
		"cast":           "Castle schematic",                   // beginning of a word
		"iron gate":      "Castle schematic",                   // all words
		"iron unicorn":   "",
		"":               "Castle schematic,Compact iron farm", // no query: the plain listing
		"  ":             "Castle schematic,Compact iron farm",
		"!!!":            "", // nothing searchable finds nothing
	}
	for query, want := range cases {
		if got := f.search(f.anon, query); got != want {
			t.Errorf("search %q = %q, want %q", query, got, want)
		}
	}
}

// The DoD case: what may not be listed is not found either.
func TestSearchRespectsVisibility(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	members := f.category(0, "Members", store.CategoryMembers)
	familyOnly := f.category(0, "Family", store.CategoryRoles, store.RoleCustom1)

	add := func(subject authz.Subject, in Input) {
		f.clock = f.clock.Add(time.Minute)
		in.Description = "All of them mention the keyword treasure."
		in.Tags = "treasuretag"
		f.create(subject, in)
	}
	add(f.ulli, published(open, "public", store.EntryPublic))
	add(f.ulli, published(open, "unlisted", store.EntryUnlisted))
	add(f.ulli, published(open, "private", store.EntryPrivate))
	add(f.ulli, input(open, "draft"))
	draftPublic := input(open, "draft-public")
	draftPublic.Visibility = store.EntryPublic
	add(f.ulli, draftPublic)
	add(f.ulli, published(members, "members-public", store.EntryPublic))
	add(f.admin, published(familyOnly, "family-public", store.EntryPublic))

	inSight := "members-public,draft-public,draft,private,unlisted,public"
	cases := []struct {
		name    string
		subject authz.Subject
		want    string
	}{
		{"visitor", f.anon, "public"},
		{"viewer", f.viewer, "members-public,public"},
		{"family", f.family, "family-public,members-public,public"},
		{"other uploader", f.olga, "members-public,public"},
		{"owner", f.ulli, inSight},
		// Staff find what members find (D-48); others' drafts, private and
		// unlisted entries reach them by link and through moderation.
		{"moderator", f.mona, "members-public,public"},
		{"admin", f.admin, "family-public,members-public,public"},
	}
	for _, tc := range cases {
		// Every way to hit the entries gives the same, permitted set.
		for _, query := range []string{"treasure", "treasuretag", "keyword treas", "ulli"} {
			want := tc.want
			if query == "ulli" {
				// The family entry belongs to the admin.
				want = strings.TrimPrefix(want, "family-public,")
			}
			got := f.list(tc.subject, ListOptions{Query: query})
			if sorted(titles(got)) != sorted(want) {
				t.Errorf("%s searching %q:\n got  %s\n want %s", tc.name, query, titles(got), want)
			}
			if wantTotal := len(strings.Split(want, ",")); got.Total != wantTotal {
				t.Errorf("%s searching %q: total = %d, want %d", tc.name, query, got.Total, wantTotal)
			}
		}
		// The title of a hidden entry is no way in either.
		for _, hidden := range []string{"private", "draft", "unlisted"} {
			got := f.search(tc.subject, hidden)
			allowed := strings.Contains(","+tc.want+",", ","+hidden+",")
			if found := strings.Contains(","+got+",", ","+hidden+","); found != allowed {
				t.Errorf("%s searching %q: found = %v, allowed = %v (got %q)", tc.name, hidden, found, allowed, got)
			}
		}
	}
}

func sorted(list string) string {
	parts := strings.Split(list, ",")
	for i := range parts {
		for j := i + 1; j < len(parts); j++ {
			if parts[j] < parts[i] {
				parts[i], parts[j] = parts[j], parts[i]
			}
		}
	}
	return strings.Join(parts, ",")
}

func TestSearchFollowsVisibilityChanges(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	id := f.create(f.ulli, published(open, "Lighthouse", store.EntryPublic))
	if got := f.search(f.anon, "lighthouse"); got != "Lighthouse" {
		t.Fatalf("published entry not found: %q", got)
	}

	// Made private: gone for others, still there for the owner.
	in := published(open, "Lighthouse", store.EntryPrivate)
	if err := f.svc.Update(ctx, f.ulli, id, in); err != nil {
		t.Fatal(err)
	}
	if got := f.search(f.anon, "lighthouse"); got != "" {
		t.Errorf("private entry found by a visitor: %q", got)
	}
	if got := f.search(f.olga, "lighthouse"); got != "" {
		t.Errorf("private entry found by another member: %q", got)
	}
	if got := f.search(f.ulli, "lighthouse"); got != "Lighthouse" {
		t.Errorf("owner does not find the own private entry: %q", got)
	}

	// Public again, but the category closes.
	if err := f.svc.Update(ctx, f.ulli, id, published(open, "Lighthouse", store.EntryPublic)); err != nil {
		t.Fatal(err)
	}
	if got := f.search(f.anon, "lighthouse"); got != "Lighthouse" {
		t.Fatalf("public entry not found again: %q", got)
	}
	if _, err := f.db.Exec("UPDATE categories SET visibility = 'members' WHERE id = ?", open); err != nil {
		t.Fatal(err)
	}
	if got := f.search(f.anon, "lighthouse"); got != "" {
		t.Errorf("entry of a members-only category found by a visitor: %q", got)
	}
	if got := f.search(f.viewer, "lighthouse"); got != "Lighthouse" {
		t.Errorf("member does not find the entry: %q", got)
	}
}

func TestSearchFollowsContentChanges(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	first := published(open, "Windmill", store.EntryPublic)
	first.Description = "Grinds wheat."
	first.Tags = "mill"
	first.OriginalAuthor = "Quixote"
	id := f.create(f.ulli, first)

	second := published(open, "Watermill", store.EntryPublic)
	second.Description = "Saws logs."
	second.Tags = "river"
	if err := f.svc.Update(ctx, f.ulli, id, second); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"windmill", "wheat", "mill", "quixote"} {
		// "mill" is no longer a tag and not the beginning of a word.
		if got := f.search(f.anon, gone); got != "" {
			t.Errorf("%q still finds %q after the change", gone, got)
		}
	}
	for _, there := range []string{"watermill", "logs", "river", "ulli"} {
		if got := f.search(f.anon, there); got != "Watermill" {
			t.Errorf("%q = %q, want the changed entry", there, got)
		}
	}

	if err := f.svc.Delete(ctx, f.ulli, id); err != nil {
		t.Fatal(err)
	}
	if got := f.search(f.admin, "watermill"); got != "" {
		t.Errorf("deleted entry still found: %q", got)
	}
	var documents int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM " + search.Table).Scan(&documents); err != nil || documents != 0 {
		t.Errorf("documents left in the index = %d (%v)", documents, err)
	}
}

func TestSearchCombinesWithCategoryAndOwner(t *testing.T) {
	f := newFixture(t)
	games := f.category(0, "Games", store.CategoryInherit)
	mods := f.category(games, "Mods", store.CategoryInherit)
	media := f.category(0, "Media", store.CategoryInherit)

	add := func(subject authz.Subject, category int64, title string) {
		f.clock = f.clock.Add(time.Minute)
		f.create(subject, published(category, title, store.EntryPublic))
	}
	add(f.ulli, games, "Dragon game")
	add(f.olga, mods, "Dragon mod")
	add(f.ulli, media, "Dragon film")
	add(f.ulli, games, "Unrelated")

	cases := []struct {
		name string
		opts ListOptions
		want string
	}{
		{"everywhere", ListOptions{Query: "dragon"}, "Dragon film,Dragon mod,Dragon game"},
		{"category with subcategories", ListOptions{Query: "dragon", Category: f.node(games)}, "Dragon mod,Dragon game"},
		{"subcategory", ListOptions{Query: "dragon", Category: f.node(mods)}, "Dragon mod"},
		{"one owner", ListOptions{Query: "dragon", OwnerID: f.ulli.UserID}, "Dragon film,Dragon game"},
		{"owner and category", ListOptions{Query: "dragon", OwnerID: f.ulli.UserID, Category: f.node(games)}, "Dragon game"},
	}
	for _, tc := range cases {
		// All three hit the title once, so the newest change decides the order.
		if got := titles(f.list(f.anon, tc.opts)); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSearchPagesAndSnippets(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	for i := range 5 {
		f.clock = f.clock.Add(time.Minute)
		in := published(open, "Beacon "+string(rune('A'+i)), store.EntryPublic)
		in.Description = strings.Repeat("Filler sentence without the word. ", 20) + "The **emerald** lies below. " +
			strings.Repeat("More filler afterwards. ", 20)
		f.create(f.ulli, in)
	}

	page := f.list(f.anon, ListOptions{Query: "emerald", PerPage: 2, Page: 2})
	if page.Total != 5 || page.Pages() != 3 || page.Page != 2 || len(page.Items) != 2 {
		t.Fatalf("page = total %d, pages %d, page %d, items %d", page.Total, page.Pages(), page.Page, len(page.Items))
	}
	if got := titles(page); got != "Beacon C,Beacon B" {
		t.Errorf("second page = %q", got)
	}
	if last := f.list(f.anon, ListOptions{Query: "emerald", PerPage: 2, Page: 9}); last.Page != 3 || titles(last) != "Beacon A" {
		t.Errorf("page past the end = page %d %q", last.Page, titles(last))
	}

	var hits []string
	var text strings.Builder
	for _, segment := range page.Items[0].Snippet {
		text.WriteString(segment.Text)
		if segment.Hit {
			hits = append(hits, segment.Text)
		}
	}
	if len(hits) != 1 || hits[0] != "emerald" {
		t.Errorf("snippet hits = %q, want [emerald]", hits)
	}
	if !strings.Contains(text.String(), "emerald lies below") || strings.Contains(text.String(), "**") {
		t.Errorf("snippet = %q", text.String())
	}

	// A plain listing carries no snippet.
	if plain := f.list(f.anon, ListOptions{}); len(plain.Items) == 0 || plain.Items[0].Snippet != nil {
		t.Errorf("plain listing has a snippet: %+v", plain.Items)
	}
}

func TestSyncSearchIndex(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	in := published(open, "Harbour", store.EntryPublic)
	in.Tags = "ships"
	f.create(f.ulli, in)
	f.create(f.olga, published(open, "Market", store.EntryPublic))

	sync := func() bool {
		t.Helper()
		rebuilt, err := f.svc.SyncSearchIndex(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rebuilt
	}
	if sync() {
		t.Error("an index in step was rebuilt")
	}

	// Documents are missing, as after restoring an older backup.
	if err := search.Clear(ctx, f.db); err != nil {
		t.Fatal(err)
	}
	if got := f.search(f.anon, "harbour"); got != "" {
		t.Fatalf("emptied index still finds %q", got)
	}
	if !sync() {
		t.Error("missing documents were not noticed")
	}
	for query, want := range map[string]string{"harbour": "Harbour", "ships": "Harbour", "olga": "Market"} {
		if got := f.search(f.anon, query); got != want {
			t.Errorf("after the rebuild %q = %q, want %q", query, got, want)
		}
	}

	// A document without an entry.
	if err := search.Index(ctx, f.db, 999, search.Document{Title: "Ghost"}); err != nil {
		t.Fatal(err)
	}
	if !sync() {
		t.Error("a document without an entry was not noticed")
	}
	var documents int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM " + search.Table).Scan(&documents); err != nil || documents != 2 {
		t.Errorf("documents = %d (%v), want 2", documents, err)
	}
	if sync() {
		t.Error("rebuilt twice")
	}
}

// Entries can vanish without the service (a cascade, a manual fix): the
// database itself keeps the index free of them.
func TestDeletedRowsLeaveTheIndex(t *testing.T) {
	f := newFixture(t)
	open := f.category(0, "Open", store.CategoryInherit)
	id := f.create(f.ulli, published(open, "Orphan", store.EntryPublic))
	if _, err := f.db.Exec("DELETE FROM entries WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	var documents int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM " + search.Table).Scan(&documents); err != nil || documents != 0 {
		t.Errorf("documents = %d (%v), want 0", documents, err)
	}
}
