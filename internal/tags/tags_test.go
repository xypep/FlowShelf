package tags

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/validation"
)

var ctx = context.Background()

func TestNormalize(t *testing.T) {
	valid := map[string]string{
		"Redstone":                  "redstone",
		"  Iron   Farm \t":          "iron farm",
		"#Survival":                 "survival",
		"## 1.21":                   "1.21",
		"C++":                       "c++",
		"c#":                        "c#",
		"ÄRGER über Öl":             "ärger über öl",
		"low_res-pack.v2":           "low_res-pack.v2",
		"日本語":                       "日本語",
		strings.Repeat("a", MaxLen): strings.Repeat("a", MaxLen),
	}
	for raw, want := range valid {
		if got, ok := Normalize(raw); !ok || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	invalid := []string{
		"", "   ", "#", "a,b", "<script>", "a/b", `quote"d`, "semi;colon", "new\x00line",
		"emoji 🙂", "per%cent", "back\\slash", strings.Repeat("a", MaxLen+1),
	}
	for _, raw := range invalid {
		if got, ok := Normalize(raw); ok {
			t.Errorf("Normalize(%q) accepted as %q", raw, got)
		}
	}
}

func TestParse(t *testing.T) {
	got, err := Parse(" Redstone, iron  farm ,\n#Redstone,, 1.21 ,IRON FARM\r\nhouse ")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"redstone", "iron farm", "1.21", "house"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %v, want %v", got, want)
	}
	if got, err := Parse("  , ,\n"); err != nil || len(got) != 0 {
		t.Errorf("empty input: %v, %v", got, err)
	}

	var errs validation.Errors
	_, err = Parse("fine, <b>bold</b>")
	if !errors.As(err, &errs) || !strings.Contains(errs["tags"], "<b>bold</b>") {
		t.Errorf("invalid tag: err = %v", err)
	}
	_, err = Parse("ok, " + strings.Repeat("x", 200))
	if !errors.As(err, &errs) || len(errs["tags"]) > 200 {
		t.Errorf("long tag: message should name a shortened tag, got %q", errs["tags"])
	}
	many := make([]string, MaxPerEntry+1)
	for i := range many {
		many[i] = fmt.Sprintf("tag%d", i)
	}
	if _, err := Parse(strings.Join(many, ",")); !errors.As(err, &errs) || !strings.Contains(errs["tags"], "at most") {
		t.Errorf("too many tags: err = %v", err)
	}
	if got, err := Parse(strings.Join(many[:MaxPerEntry], ",")); err != nil || len(got) != MaxPerEntry {
		t.Errorf("exactly the maximum: %d tags, %v", len(got), err)
	}
	// Duplicates do not count towards the maximum.
	if _, err := Parse(strings.Join(many[:MaxPerEntry], ",") + ", TAG0, tag1"); err != nil {
		t.Errorf("duplicates counted: %v", err)
	}
}

type fixture struct {
	t                    *testing.T
	db                   *sql.DB
	q                    *store.Queries
	svc                  *Service
	owner, other         int64
	games, media, hidden int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn := testutil.NewDB(t)
	f := &fixture{t: t, db: conn, q: store.New(conn), svc: NewService(conn)}
	f.owner = f.insert(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('owner', 'x', 'active', 'uploader', 1, 1)`)
	f.other = f.insert(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('other', 'x', 'active', 'uploader', 1, 1)`)
	for i, name := range []string{"games", "media", "hidden"} {
		id := f.insert(`INSERT INTO categories (slug, name, path, sort, created_at, updated_at) VALUES (?, ?, ?, ?, 1, 1)`, name, name, name, i)
		switch name {
		case "games":
			f.games = id
		case "media":
			f.media = id
		default:
			f.hidden = id
		}
	}
	return f
}

func (f *fixture) insert(query string, args ...any) int64 {
	f.t.Helper()
	res, err := f.db.Exec(query, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// entry files an entry and tags it.
func (f *fixture) entry(category, owner int64, visibility store.EntryVisibility, status store.EntryStatus, tagList string) int64 {
	f.t.Helper()
	e, err := f.q.CreateEntry(ctx, store.CreateEntryParams{
		CategoryID: category, OwnerID: owner, Title: "e", Visibility: visibility, Status: status, Now: 1,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.set(e.ID, tagList)
	return e.ID
}

func (f *fixture) set(entry int64, tagList string) {
	f.t.Helper()
	parsed, err := Parse(tagList)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := Set(ctx, f.q, entry, parsed); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) allTags() string {
	f.t.Helper()
	rows, err := f.db.Query(`SELECT name FROM tags ORDER BY name`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			f.t.Fatal(err)
		}
		names = append(names, name)
	}
	return strings.Join(names, " ")
}

func TestSetAndListTags(t *testing.T) {
	f := newFixture(t)
	first := f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, "Redstone, Farm, zebra")
	second := f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, "farm, house")

	if got, _ := OfEntry(ctx, f.q, first); !reflect.DeepEqual(got, []string{"redstone", "farm", "zebra"}) {
		t.Errorf("tags in the order entered = %v", got)
	}
	// One row per tag, however often and in whatever case it was typed.
	if got := f.allTags(); got != "farm house redstone zebra" {
		t.Errorf("stored tags = %q", got)
	}

	// Replacing drops tags that are no longer used anywhere, keeps shared ones.
	f.set(first, "zebra, farm, door")
	if got, _ := OfEntry(ctx, f.q, first); !reflect.DeepEqual(got, []string{"zebra", "farm", "door"}) {
		t.Errorf("after replacing = %v", got)
	}
	if got := f.allTags(); got != "door farm house zebra" {
		t.Errorf("stored tags after replacing = %q", got)
	}
	if got, _ := OfEntry(ctx, f.q, second); !reflect.DeepEqual(got, []string{"farm", "house"}) {
		t.Errorf("other entry changed: %v", got)
	}
	f.set(first, "")
	if got, _ := OfEntry(ctx, f.q, first); len(got) != 0 {
		t.Errorf("tags after clearing = %v", got)
	}
	if got := f.allTags(); got != "farm house" {
		t.Errorf("stored tags after clearing = %q", got)
	}
}

func TestCleanupRemovesTagsOfDeletedEntries(t *testing.T) {
	f := newFixture(t)
	gone := f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, "only-here, shared")
	f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, "shared")
	if _, err := f.db.Exec(`DELETE FROM entries WHERE id = ?`, gone); err != nil {
		t.Fatal(err)
	}
	if got := f.allTags(); got != "only-here shared" {
		t.Fatalf("before cleanup = %q", got)
	}
	n, err := f.svc.Cleanup(ctx)
	if err != nil || n != 1 {
		t.Errorf("Cleanup = %d, %v; want 1", n, err)
	}
	if got := f.allTags(); got != "shared" {
		t.Errorf("after cleanup = %q", got)
	}
}

func names(list []Suggestion) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = fmt.Sprintf("%s:%d", s.Name, s.Uses)
	}
	return strings.Join(out, " ")
}

func TestSuggestByPrefixAndUse(t *testing.T) {
	f := newFixture(t)
	for _, list := range []string{"farm, redstone", "farm, fast", "farm, redstone, factory", "100, a_b, axb"} {
		f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, list)
	}
	anon := authz.EntryScope{}
	visible := []int64{f.games}
	cases := []struct {
		prefix  string
		exclude []string
		want    string
	}{
		{"f", nil, "farm:3 factory:1 fast:1"},
		{"FA", nil, "farm:3 factory:1 fast:1"},
		{" Far ", nil, "farm:3"},
		{"f", []string{"farm", "fast"}, "factory:1"},
		{"x", nil, ""},
		{"", nil, "farm:3 redstone:2 100:1 a_b:1 axb:1 factory:1 fast:1"},  // most used first, then by name
		{"a_", nil, "a_b:1"},                                               // "_" is not a wildcard
		{"%", nil, "farm:3 redstone:2 100:1 a_b:1 axb:1 factory:1 fast:1"}, // not a tag: treated like no prefix
	}
	for _, c := range cases {
		got, err := f.svc.Suggest(ctx, visible, anon, c.prefix, c.exclude)
		if err != nil {
			t.Fatal(err)
		}
		if names(got) != c.want {
			t.Errorf("Suggest(%q, without %v) = %q, want %q", c.prefix, c.exclude, names(got), c.want)
		}
	}
}

func TestSuggestIsLimited(t *testing.T) {
	f := newFixture(t)
	var list []string
	for i := 0; i < MaxSuggestions+5; i++ {
		list = append(list, fmt.Sprintf("t%02d", i))
	}
	f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, strings.Join(list, ","))
	got, err := f.svc.Suggest(ctx, []int64{f.games}, authz.EntryScope{}, "t", nil)
	if err != nil || len(got) != MaxSuggestions {
		t.Errorf("%d suggestions, %v; want %d", len(got), err, MaxSuggestions)
	}
	// Excluded tags do not eat into the limit.
	got, _ = f.svc.Suggest(ctx, []int64{f.games}, authz.EntryScope{}, "t", list[:3])
	if len(got) != MaxSuggestions || got[0].Name != "t03" {
		t.Errorf("with exclusions: %s", names(got))
	}
}

// Tag names must not reveal what a person cannot see.
func TestSuggestOnlyUsesEntriesThePersonMayList(t *testing.T) {
	f := newFixture(t)
	f.entry(f.games, f.owner, store.EntryPublic, store.EntryPublished, "s-public")
	f.entry(f.games, f.owner, store.EntryPrivate, store.EntryPublished, "s-private")
	f.entry(f.games, f.owner, store.EntryUnlisted, store.EntryPublished, "s-unlisted")
	f.entry(f.games, f.owner, store.EntryPublic, store.EntryDraft, "s-draft")
	f.entry(f.hidden, f.owner, store.EntryPublic, store.EntryPublished, "s-hidden-category")
	f.entry(f.media, f.other, store.EntryPrivate, store.EntryDraft, "s-others-own")

	everywhere := []int64{f.games, f.media, f.hidden}
	withoutHidden := []int64{f.games, f.media}
	cases := []struct {
		name       string
		categories []int64
		scope      authz.EntryScope
		want       string
	}{
		{"anonymous", withoutHidden, authz.EntryScope{}, "s-public:1"},
		{"other member", withoutHidden, authz.EntryScope{OwnerID: f.other}, "s-others-own:1 s-public:1"},
		{"owner", withoutHidden, authz.EntryScope{OwnerID: f.owner}, "s-draft:1 s-private:1 s-public:1 s-unlisted:1"},
		{"owner who can see the hidden category", everywhere, authz.EntryScope{OwnerID: f.owner},
			"s-draft:1 s-hidden-category:1 s-private:1 s-public:1 s-unlisted:1"},
		{"staff without the hidden category", withoutHidden, authz.EntryScope{All: true, OwnerID: f.other},
			"s-draft:1 s-others-own:1 s-private:1 s-public:1 s-unlisted:1"},
		{"staff with every category", everywhere, authz.EntryScope{All: true},
			"s-draft:1 s-hidden-category:1 s-others-own:1 s-private:1 s-public:1 s-unlisted:1"},
		{"no visible category", nil, authz.EntryScope{All: true}, ""},
	}
	for _, c := range cases {
		got, err := f.svc.Suggest(ctx, c.categories, c.scope, "s-", nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if names(got) != c.want {
			t.Errorf("%s: %q, want %q", c.name, names(got), c.want)
		}
	}
}
