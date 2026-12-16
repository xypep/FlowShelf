package templates

import (
	"testing"
	"time"
)

func TestLibraryURL(t *testing.T) {
	for _, tc := range []struct{ shelf, query, want string }{
		{"", "", "/library"},
		{"draft", "", "/library?show=draft"},
		{"", "iron farm", "/library?q=iron+farm"},
		{"private", "a&b=c", "/library?q=a%26b%3Dc&show=private"},
	} {
		if got := LibraryURL(tc.shelf, tc.query); got != tc.want {
			t.Errorf("LibraryURL(%q, %q) = %q, want %q", tc.shelf, tc.query, got, tc.want)
		}
	}
}

func TestLibrarySummary(t *testing.T) {
	rows := func(n int) []LibraryRow { return make([]LibraryRow, n) }
	for _, tc := range []struct {
		view LibraryView
		want string
	}{
		{LibraryView{Rows: rows(6), First: 1, Pager: Pager{Total: 6}}, "Showing 6 of 6"},
		{LibraryView{Rows: rows(1), First: 1, Pager: Pager{Total: 1}}, "Showing 1 of 1"},
		{LibraryView{Rows: rows(24), First: 1, Pager: Pager{Total: 57}}, "Showing 1–24 of 57"},
		{LibraryView{Rows: rows(24), First: 25, Pager: Pager{Total: 57}}, "Showing 25–48 of 57"},
		{LibraryView{Rows: rows(9), First: 49, Pager: Pager{Total: 57}}, "Showing 49–57 of 57"},
	} {
		if got := tc.view.Summary(); got != tc.want {
			t.Errorf("Summary() = %q, want %q", got, tc.want)
		}
	}
}

// An empty list always says why and offers exactly one way back to entries.
func TestLibraryEmptyStates(t *testing.T) {
	for _, tc := range []struct {
		shelf, query           string
		heading, label, target string
	}{
		{"", "zzz", "No entries match “zzz”", "Clear search", "/library"},
		{"private", "zzz", "No entries match “zzz”", "Search all entries", "/library?q=zzz"},
		{"draft", "", "Nothing on this shelf", "Show all entries", "/library"},
		{"private", "", "Nothing on this shelf", "Show all entries", "/library"},
		{"unlisted", "", "Nothing on this shelf", "Show all entries", "/library"},
		{"public", "", "Nothing on this shelf", "Show all entries", "/library"},
	} {
		v := LibraryView{Shelf: tc.shelf, Query: tc.query}
		if v.EmptyHeading() != tc.heading || v.ResetLabel() != tc.label || v.ResetURL() != tc.target {
			t.Errorf("shelf %q, query %q: %q, %q → %q", tc.shelf, tc.query, v.EmptyHeading(), v.ResetLabel(), v.ResetURL())
		}
		if v.EmptyReason() == "" {
			t.Errorf("shelf %q, query %q: no reason given", tc.shelf, tc.query)
		}
	}
	// Each shelf explains itself in its own words.
	seen := map[string]string{}
	for _, shelf := range []string{"public", "unlisted", "private", "draft"} {
		reason := LibraryView{Shelf: shelf}.EmptyReason()
		if other, dup := seen[reason]; dup {
			t.Errorf("shelves %q and %q give the same reason", shelf, other)
		}
		seen[reason] = shelf
	}
}

func TestLibraryRowFigures(t *testing.T) {
	row := LibraryRow{Views: 4812, Downloads: 12}
	if row.ViewsText() != "4.8k" || row.DownloadsText() != "12" {
		t.Errorf("published: %q, %q", row.ViewsText(), row.DownloadsText())
	}
	row.Badges.Draft = true
	if row.ViewsText() != "–" || row.DownloadsText() != "–" {
		t.Errorf("draft: %q, %q, want dashes", row.ViewsText(), row.DownloadsText())
	}
}

func TestProfileURL(t *testing.T) {
	for name, want := range map[string]string{
		"ulli": "/u/ulli", "Ada.L-1_x": "/u/Ada.L-1_x", "a b/c?d": "/u/a%20b%2Fc%3Fd",
	} {
		if got := ProfileURL(name); got != want {
			t.Errorf("ProfileURL(%q) = %q, want %q", name, got, want)
		}
	}
	if got := ProfileTabURL("ulli", ""); got != "/u/ulli" {
		t.Errorf("uploads tab = %q", got)
	}
	if got := ProfileTabURL("ulli", ProfileTabCollections); got != "/u/ulli?tab=collections" {
		t.Errorf("collections tab = %q", got)
	}
}

func TestProfileView(t *testing.T) {
	v := ProfileView{
		Username: "ulli", JoinedAt: time.Date(2026, time.October, 31, 23, 30, 0, 0, time.UTC).Unix(),
		Uploads: 12, Views: 18423, Downloads: 999, Verified: 5,
	}
	if v.Joined() != "Member since Oct 2026" || v.Initial() != "U" {
		t.Errorf("joined %q, initial %q", v.Joined(), v.Initial())
	}
	stats := v.Stats()
	want := []EntryStat{
		{Label: "Uploads", Value: "12"}, {Label: "Total views", Value: "18k", Title: "18423"},
		{Label: "Total downloads", Value: "999"}, {Label: "Verified entries", Value: "5"},
	}
	if len(stats) != len(want) {
		t.Fatalf("stats = %+v", stats)
	}
	for i := range want {
		if stats[i] != want[i] {
			t.Errorf("stat %d = %+v, want %+v", i, stats[i], want[i])
		}
	}
	tabs := v.Tabs()
	if len(tabs) != 2 || !tabs[0].Current || tabs[1].Current || tabs[1].URL != "/u/ulli?tab=collections" {
		t.Errorf("tabs = %+v", tabs)
	}
	v.Tab = ProfileTabCollections
	if tabs := v.Tabs(); tabs[0].Current || !tabs[1].Current {
		t.Errorf("collections tabs = %+v", tabs)
	}
	// The empty profile speaks to its owner, and about the member to others.
	if v.EmptyHeading() != "No public entries" || v.EmptyReason() != "ulli has not published anything you can see." {
		t.Errorf("other: %q, %q", v.EmptyHeading(), v.EmptyReason())
	}
	v.Own = true
	if v.EmptyHeading() != "No public entries yet" || v.EmptyReason() == "" {
		t.Errorf("own: %q, %q", v.EmptyHeading(), v.EmptyReason())
	}
}
