package templates

import (
	"net/url"
	"strconv"
)

// LibraryShelfParam and LibrarySearchParam are the query parameters of the
// library: the shelf (public, unlisted, private, draft) and the search.
const (
	LibraryShelfParam  = "show"
	LibrarySearchParam = "q"
)

// LibraryURL is the address of the library with a shelf and a search; both
// may be empty.
func LibraryURL(shelf, query string) string {
	values := url.Values{}
	if shelf != "" {
		values.Set(LibraryShelfParam, shelf)
	}
	if query != "" {
		values.Set(LibrarySearchParam, query)
	}
	if len(values) == 0 {
		return LibraryPath
	}
	return LibraryPath + "?" + values.Encode()
}

// LibraryShelf is one segment of the library's filter.
type LibraryShelf struct {
	Label   string
	URL     string
	Count   int
	Current bool
}

// LibraryRow is one of the viewer's own entries.
type LibraryRow struct {
	ID       int64
	Title    string
	Category string // full category name path
	// Picture is the cover, nil for an entry without pictures.
	Picture   *Picture
	Badges    EntryBadges
	Views     int64
	Downloads int64
	UpdatedAt int64
	// Sync is the state of the entry's repository sync, one of the Sync
	// constants; SyncOff for an entry that follows no repository.
	Sync string
}

// ViewsText and DownloadsText are the numbers of a row. A draft has never
// been open to anybody, so it shows a dash instead of a zero.
func (r LibraryRow) ViewsText() string     { return r.count(r.Views) }
func (r LibraryRow) DownloadsText() string { return r.count(r.Downloads) }

func (r LibraryRow) count(n int64) string {
	if r.Badges.Draft {
		return "–"
	}
	return FormatCount(n)
}

// LibraryView is the data of the "your entries" page.
type LibraryView struct {
	Rows      []LibraryRow
	Pager     Pager
	CanCreate bool
	// Owned is how many entries the viewer has at all, whatever the
	// shelf and the search show of them.
	Owned   int
	Shelves []LibraryShelf
	// Shelf is the chosen shelf, empty for all of them.
	Shelf string
	Query string
	// First is the position of the first row among all matches.
	First int
}

// Summary says which part of the matches the page shows: "Showing 6 of 6",
// "Showing 25–48 of 57".
func (v LibraryView) Summary() string {
	total := strconv.Itoa(v.Pager.Total)
	if v.First <= 1 && len(v.Rows) >= v.Pager.Total {
		return "Showing " + total + " of " + total
	}
	last := v.First + len(v.Rows) - 1
	return "Showing " + strconv.Itoa(v.First) + "–" + strconv.Itoa(last) + " of " + total
}

// EmptyHeading names what the shelf or the search did not find.
func (v LibraryView) EmptyHeading() string {
	if v.Query != "" {
		return "No entries match “" + v.Query + "”"
	}
	return "Nothing on this shelf"
}

// EmptyReason says why the list is empty and what would fill it.
func (v LibraryView) EmptyReason() string {
	switch {
	case v.Query != "" && v.Shelf != "":
		return "The search only looks at the chosen shelf. Check the spelling or search all your entries."
	case v.Query != "":
		return "The search looks at titles, descriptions and tags of your own entries. Check the spelling or try fewer words."
	}
	switch v.Shelf {
	case "draft":
		return "Entries you save without publishing them wait here."
	case "private":
		return "Published entries that only you and the moderators can open are listed here."
	case "unlisted":
		return "Published entries that open only with their link are listed here."
	}
	return "Entries you publish for everybody are listed here."
}

// ResetURL leads from an empty list back to one with entries: first out
// of the search, then out of the shelf.
func (v LibraryView) ResetURL() string {
	if v.Query != "" && v.Shelf != "" {
		return LibraryURL("", v.Query)
	}
	return LibraryPath
}

// ResetLabel names where ResetURL leads.
func (v LibraryView) ResetLabel() string {
	if v.Query != "" && v.Shelf != "" {
		return "Search all entries"
	}
	if v.Query != "" {
		return "Clear search"
	}
	return "Show all entries"
}
