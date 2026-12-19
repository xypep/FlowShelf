package web

import (
	"net/http"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/search"
	"github.com/xypep/flowshelf/web/templates"
)

// handleSearch is the global search. It finds exactly the entries the
// visitor could also come across in a listing: the rule lives in
// entries.List (authz.EntryScope), not here.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	view := templates.SearchView{
		Query:    search.Normalize(r.URL.Query().Get("q")),
		Verified: r.URL.Query().Get(templates.SearchVerifiedParam) == "1",
	}
	if view.Query != "" {
		listing, err := s.entries.List(r.Context(), who, entries.ListOptions{
			Query: view.Query, VerifiedOnly: view.Verified, Page: pageParam(r),
		})
		if err != nil {
			s.serverError(w, r, "search entries", err)
			return
		}
		view.Searched = true
		view.Rows = entryRows(listing, who)
		view.Pager = pagerOf(listing, view.URL())
	}
	// Result pages are not worth indexing and may name what was searched.
	noIndex(w)
	s.render(w, r, http.StatusOK, templates.SearchPage(s.pageWithFlash(w, r, searchTitle(view.Query)), view))
}

// noIndex keeps a page out of search engines. A private instance already
// says so for every page (see securityHeaders).
func noIndex(w http.ResponseWriter) {
	if w.Header().Get("X-Robots-Tag") == "" {
		w.Header().Set("X-Robots-Tag", "noindex")
	}
}

func searchTitle(query string) string {
	if query == "" {
		return "Search"
	}
	return "Search: " + query
}

// snippetOf converts the hits of a search for the templates.
func snippetOf(segments []search.Segment) []templates.Mark {
	if len(segments) == 0 {
		return nil
	}
	marks := make([]templates.Mark, 0, len(segments))
	for _, segment := range segments {
		marks = append(marks, templates.Mark{Text: segment.Text, Hit: segment.Hit})
	}
	return marks
}
