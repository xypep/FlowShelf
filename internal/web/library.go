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
			Badges: rowBadges(item),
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
	rows := libraryRows(listing)
	if err := s.addSyncStates(r, rows); err != nil {
		s.serverError(w, r, "load sync of own entries", err)
		return
	}
	view := templates.LibraryView{
		Rows:      rows,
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

// addSyncStates fills in how the repository sync of each row is doing.
func (s *Server) addSyncStates(r *http.Request, rows []templates.LibraryRow) error {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	states, err := s.sync.StatusOf(r.Context(), ids)
	if err != nil {
		return err
	}
	paused := false
	if len(states) > 0 {
		on, err := s.sync.Enabled(r.Context())
		if err != nil {
			return err
		}
		paused = !on
	}
	for i, row := range rows {
		rows[i].Sync = templates.SyncOff
		if status, ok := states[row.ID]; ok {
			rows[i].Sync = syncStateName(status, paused)
		}
	}
	return nil
}
