package search

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/testutil"
)

var ctx = context.Background()

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"   ":                     "",
		"  iron   farm ":          "iron farm",
		"iron\tfarm\nnow":         "iron farm now",
		"a\x00b\x02c":             "a b c",
		strings.Repeat("ä", 150):  strings.Repeat("ä", MaxQueryLen),
		strings.Repeat("ab ", 60): strings.Repeat("ab ", 33) + "a", // cut after 100 characters
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchQuotesEveryWord(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"  ":                      "",
		"iron":                    `"iron"*`,
		"Iron  Farm":              `"Iron"* "Farm"*`,
		"1.21":                    `"1.21"*`,
		"iron-farm":               `"iron-farm"*`,
		`"iron farm"`:             `"iron"* "farm"*`,
		`say "hi`:                 `"say"* "hi"*`,
		"- * ( ) :":               "",
		"farm -":                  `"farm"*`,
		"title:secret":            `"title:secret"*`,
		"a OR b":                  `"a"* "OR"* "b"*`,
		"NEAR(a b)":               `"NEAR(a"* "b)"*`,
		"a* ^b":                   `"a*"* "^b"*`,
		"Bücher größe":            `"Bücher"* "größe"*`,
		"1 2 3 4 5 6 7 8 9 10 11": `"1"* "2"* "3"* "4"* "5"* "6"* "7"* "8"*`,
	}
	for in, want := range cases {
		if got := Match(in); got != want {
			t.Errorf("Match(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestSegments(t *testing.T) {
	cases := []struct {
		in   string
		want []Segment
	}{
		{"", nil},
		{"plain text", []Segment{{Text: "plain text"}}},
		{"an \x02iron\x03 farm", []Segment{{Text: "an "}, {Text: "iron", Hit: true}, {Text: " farm"}}},
		{"\x02iron\x03 \x02farm\x03", []Segment{{Text: "iron", Hit: true}, {Text: " "}, {Text: "farm", Hit: true}}},
		{"cut \x02off", []Segment{{Text: "cut "}, {Text: "off", Hit: true}}},
		{"empty \x02\x03 hit", []Segment{{Text: "empty "}, {Text: " hit"}}},
	}
	for _, tc := range cases {
		if got := Segments(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Segments(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

// find returns the IDs of the documents matching a typed query, best first.
func find(t *testing.T, conn *sql.DB, query string) []int64 {
	t.Helper()
	match := Match(query)
	if match == "" {
		return nil
	}
	rows, err := conn.QueryContext(ctx, "SELECT rowid FROM "+Table+" WHERE "+Table+" MATCH ? ORDER BY "+Relevance+", rowid", match)
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	return ids
}

func index(t *testing.T, conn *sql.DB, id int64, doc Document) {
	t.Helper()
	if err := Index(ctx, conn, id, doc); err != nil {
		t.Fatal(err)
	}
}

func TestIndexFindsEveryColumn(t *testing.T) {
	conn := testutil.NewDB(t)
	index(t, conn, 1, Document{Title: "Compact iron farm", Description: "Produces ingots for everyone.",
		Tags: []string{"redstone", "1.21"}, Authors: []string{"ulli", "Ilmango"}})
	index(t, conn, 2, Document{Title: "Castle schematic", Description: "A big castle with an iron gate.",
		Tags: []string{"building"}, Authors: []string{"olga"}})

	cases := []struct {
		query string
		want  []int64
	}{
		{"compact", []int64{1}},       // title
		{"ingots", []int64{1}},        // description
		{"redstone", []int64{1}},      // tag
		{"1.21", []int64{1}},          // tag with punctuation
		{"ilmango", []int64{1}},       // original author
		{"olga", []int64{2}},          // owner
		{"iron", []int64{1, 2}},       // title beats description
		{"IRON", []int64{1, 2}},       // case does not matter
		{"cast", []int64{2}},          // beginning of a word
		{"iron castle", []int64{2}},   // every word must occur
		{"iron unicorn", nil},         // one word missing
		{"astle", nil},                // not the middle of a word
		{"olga ilmango", nil},         // names of different entries
		{"redstone building", nil},    // tags of different entries
		{"building olga", []int64{2}}, // words from different columns
		{"schematic castle", []int64{2}},
	}
	for _, tc := range cases {
		if got := find(t, conn, tc.query); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("search %q = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestIndexIgnoresAccents(t *testing.T) {
	conn := testutil.NewDB(t)
	index(t, conn, 1, Document{Title: "Bücher für Größe"})
	for _, query := range []string{"bücher", "bucher", "BÜCHER", "für", "fur"} {
		if got := find(t, conn, query); len(got) != 1 {
			t.Errorf("search %q found %v, want the entry", query, got)
		}
	}
}

func TestIndexReplacesAndRemoves(t *testing.T) {
	conn := testutil.NewDB(t)
	index(t, conn, 7, Document{Title: "Old title", Tags: []string{"gone"}})
	index(t, conn, 7, Document{Title: "New title"})
	if got := find(t, conn, "old"); got != nil {
		t.Errorf("old title still found: %v", got)
	}
	if got := find(t, conn, "gone"); got != nil {
		t.Errorf("removed tag still found: %v", got)
	}
	if got := find(t, conn, "new"); !reflect.DeepEqual(got, []int64{7}) {
		t.Errorf("new title = %v", got)
	}
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM " + Table).Scan(&count); err != nil || count != 1 {
		t.Errorf("documents = %d (%v), want 1", count, err)
	}
	if err := Remove(ctx, conn, 7); err != nil {
		t.Fatal(err)
	}
	if got := find(t, conn, "title"); got != nil {
		t.Errorf("removed entry still found: %v", got)
	}
	index(t, conn, 8, Document{Title: "Another"})
	if err := Clear(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if got := find(t, conn, "another"); got != nil {
		t.Errorf("cleared index still finds %v", got)
	}
}

// Whatever is typed must run as a search and never as FTS5 syntax or SQL.
func TestTypedSyntaxIsNeverInterpreted(t *testing.T) {
	conn := testutil.NewDB(t)
	index(t, conn, 1, Document{Title: "Public thing", Description: "harmless", Authors: []string{"ulli"}})
	index(t, conn, 2, Document{Title: "Other", Description: "secret plans"})

	queries := []string{
		`"`, `""`, `"""`, `a"b`, `'`, `';--`, `*`, `a*`, `^a`, `a AND`, `AND`, `OR`, `NOT`, `a NOT b`,
		`NEAR(a b, 2)`, `title:public`, `{title description}:secret`, `-title:public`, `a + b`, `(`, `)`, `((a)`,
		`public OR secret`, `thing) OR (secret`, `\`, `%`, `_`, `a:b:c`, `col:`, `:`, "\x00", "a\x02b",
		`1; DROP TABLE entries`, strings.Repeat(`"`, 99), strings.Repeat("x ", 500), "💾", "日本語",
	}
	for _, query := range queries {
		find(t, conn, query) // fails the test on any query error
	}
	// Operators are words, not logic: "public OR secret" needs all three words.
	if got := find(t, conn, "public OR secret"); got != nil {
		t.Errorf(`"public OR secret" = %v, want nothing`, got)
	}
	// A column filter is not a filter.
	if got := find(t, conn, "title:secret"); got != nil {
		t.Errorf(`"title:secret" = %v, want nothing`, got)
	}
	if got := find(t, conn, "description:secret"); got != nil {
		t.Errorf(`"description:secret" = %v, want nothing`, got)
	}
	// The tables are still there.
	var n int
	if err := conn.QueryRow("SELECT COUNT(*) FROM entries").Scan(&n); err != nil {
		t.Errorf("entries table: %v", err)
	}
}

func TestSnippetMarksHits(t *testing.T) {
	conn := testutil.NewDB(t)
	long := strings.Repeat("filler words go here. ", 30) + "The golden apple is hidden. " + strings.Repeat("more filler follows. ", 30)
	index(t, conn, 1, Document{Title: "Orchard", Description: long})
	index(t, conn, 2, Document{Title: "Apple pie", Description: "Tastes \x02great\x03 warm."})

	snippetOf := func(id int64, query string) []Segment {
		var raw string
		err := conn.QueryRowContext(ctx, "SELECT "+Snippet+" FROM "+Table+" WHERE "+Table+" MATCH ? AND rowid = ?", Match(query), id).Scan(&raw)
		if err != nil {
			t.Fatalf("snippet %d %q: %v", id, query, err)
		}
		return Segments(raw)
	}

	var hits []string
	var text strings.Builder
	for _, s := range snippetOf(1, "apple") {
		text.WriteString(s.Text)
		if s.Hit {
			hits = append(hits, s.Text)
		}
	}
	if !reflect.DeepEqual(hits, []string{"apple"}) {
		t.Errorf("hits = %q, want [apple]", hits)
	}
	if !strings.Contains(text.String(), "golden apple is hidden") || len(text.String()) > 400 {
		t.Errorf("snippet is not a short piece around the hit: %q", text.String())
	}

	// A hit in the title only: the snippet is the start of the description,
	// and markers typed into a text never count as hits.
	for _, s := range snippetOf(2, "pie") {
		if s.Hit {
			t.Errorf("unexpected hit %q", s.Text)
		}
	}
}
