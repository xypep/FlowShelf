package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/web/templates"
)

// handleEntryVerify sets or removes the verified mark of an entry. The
// route is open to moderators only; the service checks the right again
// together with what the moderator may see.
func (s *Server) handleEntryVerify(w http.ResponseWriter, r *http.Request) {
	id := positiveID(chi.URLParam(r, "id"))
	on := r.PostFormValue("on") == "1"
	err := s.entries.SetVerified(r.Context(), subject(r), id, on)
	flash := "entry-unverified"
	if on {
		flash = "entry-verified"
	}
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return
	case errors.Is(err, entries.ErrForbidden):
		s.allow(w, r, false)
		return
	case errors.Is(err, entries.ErrNotPublished):
		flash = "entry-verify-draft"
	case err != nil:
		s.serverError(w, r, "set verified mark", err)
		return
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, templates.EntryURL(id), http.StatusSeeOther)
}
