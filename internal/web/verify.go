package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/reports"
	"github.com/xypep/flowshelf/web/templates"
)

// entryMark describes one of the marks staff sets on an entry with a
// switch: how it is stored and what the next page says about it.
type entryMark struct {
	what string // for the log
	set  func(r *http.Request, id int64, on bool) error
	// refused is the reason an entry cannot carry the mark, with the
	// message for it; nil for a mark every entry can carry.
	refused           error
	onFlash, offFlash string
	refusedFlash      string
}

// handleEntryVerify sets or removes the verified mark of an entry. The
// route is open to moderators only; the service checks the right again
// together with what the moderator may see.
func (s *Server) handleEntryVerify(w http.ResponseWriter, r *http.Request) {
	s.setEntryMark(w, r, entryMark{
		what: "set verified mark",
		set: func(r *http.Request, id int64, on bool) error {
			return s.entries.SetVerified(r.Context(), subject(r), id, on)
		},
		refused: entries.ErrNotPublished, refusedFlash: "entry-verify-draft",
		onFlash: "entry-verified", offFlash: "entry-unverified",
	})
}

// handleEntryPin pins an entry to the home page or takes it down. The
// route is open to admins only; the service checks the right again.
func (s *Server) handleEntryPin(w http.ResponseWriter, r *http.Request) {
	s.setEntryMark(w, r, entryMark{
		what: "set pin",
		set: func(r *http.Request, id int64, on bool) error {
			return s.entries.SetPinned(r.Context(), subject(r), id, on)
		},
		refused: entries.ErrNotPublic, refusedFlash: "entry-pin-not-public",
		onFlash: "entry-pinned", offFlash: "entry-unpinned",
	})
}

func (s *Server) setEntryMark(w http.ResponseWriter, r *http.Request, mark entryMark) {
	id := positiveID(chi.URLParam(r, "id"))
	on := r.PostFormValue("on") == "1"
	flash := mark.offFlash
	if on {
		flash = mark.onFlash
	}
	err := mark.set(r, id, on)
	switch {
	case errors.Is(err, entries.ErrNotFound), errors.Is(err, reports.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return
	case errors.Is(err, entries.ErrForbidden), errors.Is(err, reports.ErrForbidden):
		s.allow(w, r, false)
		return
	case mark.refused != nil && errors.Is(err, mark.refused):
		flash = mark.refusedFlash
	case err != nil:
		s.serverError(w, r, mark.what, err)
		return
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, templates.EntryURL(id), http.StatusSeeOther)
}
