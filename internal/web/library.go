package web

import (
	"net/http"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/search"
	"github.com/xypep/flowshelf/web/templates"
)

// libraryShelves are the segments of the library's filter, in order.
var libraryShelves = []struct {
	state entries.State
	label string
}{
	{entries.StateAny, "All"},
	{entries.StatePublic, "Public"},
	{entries.StateUnlisted, "Unlisted"},
	{entries.StatePrivate, "Private"},
	{entries.StateDraft, "Drafts"},
}

// shelfParam reads the chosen shelf; anything unknown means all of them.
func shelfParam(r *http.Request) entries.State {
	state := entries.State(r.URL.Query().Get(templates.LibraryShelfParam))
	if !state.Valid() {
		return entries.StateAny
	}
	return state
}

// shelfSegments builds the filter. "Unlisted" only takes room when the
// viewer has such entries or is looking at that shelf.
func shelfSegments(counts entries.StateCounts, current entries.State, query string) []templates.LibraryShelf {
	segments := make([]templates.LibraryShelf, 0, len(libraryShelves))
	for _, shelf := range libraryShelves {
		if shelf.state == entries.StateUnlisted && counts.Unlisted == 0 && current != shelf.state {
			continue
		}
		segments = append(segments, templates.LibraryShelf{
			Label: shelf.label, URL: templates.LibraryURL(string(shelf.state), query),
			Count: counts.Of(shelf.state), Current: shelf.state == current,
		})
	}
	return segments
}

func libraryRows(listing entries.Listing) []templates.LibraryRow {
	rows := make([]templates.LibraryRow, 0, len(listing.Items))
	for _, item := range listing.Items {
		row := templates.LibraryRow{
			ID: item.ID, Title: item.Title, Category: categoryPath(item.Category),
			Badges: badgesOf(item.Visibility, item.Status),
			Views:  item.Views, Downloads: item.Downloads, UpdatedAt: item.UpdatedAt,
		}
		if item.Cover != nil {
			picture := templates.PictureOf(item.Cover.EntryID, item.Cover.ImageID, item.Cover.Width, item.Cover.Height)
			row.Picture = &picture
		}
		rows = append(rows, row)
	}
	return rows
}

// handleLibrary lists the viewer's own entries. Staff see other people's
// entries elsewhere: the owner filter keeps the library personal.
func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	state := shelfParam(r)
	query := search.Normalize(r.URL.Query().Get(templates.LibrarySearchParam))

	counts, err := s.entries.CountByState(r.Context(), who, who.UserID)
	if err != nil {
		s.serverError(w, r, "count own entries", err)
		return
	}
	listing, err := s.entries.List(r.Context(), who, entries.ListOptions{
		OwnerID: who.UserID, State: state, Query: query, Page: pageParam(r),
	})
	if err != nil {
		s.serverError(w, r, "list own entries", err)
		return
	}
	view := templates.LibraryView{
		Rows:      libraryRows(listing),
		Pager:     pagerOf(listing, templates.LibraryURL(string(state), query)),
		CanCreate: authz.Can(who, authz.CreateEntry),
		Owned:     counts.All,
		Shelves:   shelfSegments(counts, state, query),
		Shelf:     string(state),
		Query:     query,
		First:     (listing.Page-1)*listing.PerPage + 1,
	}
	s.render(w, r, http.StatusOK, templates.LibraryPage(s.pageWithFlash(w, r, "Library"), view))
}

// handleFavorites and handleCollections are the viewer's own shelves of
// other people's work.
func (s *Server) handleFavorites(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, templates.FavoritesPage(s.pageWithFlash(w, r, "Favorites")))
}

func (s *Server) handleCollections(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, templates.CollectionsPage(s.pageWithFlash(w, r, "Collections")))
}
