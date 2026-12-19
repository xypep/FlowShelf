package web

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/web/templates"
)

// textViews prepares the text contents of the current version for the
// entry page.
func textViews(e entries.Entry) []templates.EntryText {
	views := make([]templates.EntryText, 0, len(e.Texts))
	for _, text := range e.Texts {
		view := templates.EntryText{
			ID: text.ID, Name: text.Name(), Blueprint: text.IsBlueprint(),
			Preview: text.Preview, Truncated: text.Truncated(), Size: text.Size,
			URL: templates.EntryTextURL(e.ID, text.ID),
		}
		if text.IsBlueprint() {
			info := text.Blueprint
			view.Facts = templates.BlueprintFacts(info.Kind.Name(), info.Blueprints, info.Entities, info.GameVersion, info.Kind == "blueprint_book")
		}
		views = append(views, view)
	}
	return views
}

// textFileName turns the name of a text into a file name: letters, digits
// and a few marks, ".txt" at the end.
func textFileName(name string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_', r == '.':
			return r
		case unicode.IsSpace(r):
			return '-'
		}
		return -1
	}, name)
	clean = strings.Trim(clean, "-.")
	if clean == "" {
		clean = "text"
	}
	if len(clean) > 80 {
		clean = clean[:80]
	}
	return clean + ".txt"
}

// handleText sends a text content as plain text: for "Download as .txt"
// and for the copy button, which reads it from here. The rules are those
// of the files of the entry.
func (s *Server) handleText(w http.ResponseWriter, r *http.Request) {
	entryID, textID := positiveID(chi.URLParam(r, "id")), positiveID(chi.URLParam(r, "text"))
	text, err := s.entries.TextBody(r.Context(), subject(r), entryID, textID)
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
		return
	case errors.Is(err, entries.ErrSignInRequired):
		s.redirectToLogin(w, r)
		return
	case err != nil:
		s.serverError(w, r, "load text", err)
		return
	}
	name := entries.TextOf(text).Name()
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Disposition", attachment(textFileName(name)))
	h.Set("ETag", `"`+text.Hash+`"`)
	h.Set("Cache-Control", "private, no-cache")
	noIndex(w)
	http.ServeContent(w, r, "", time.Unix(text.CreatedAt, 0), strings.NewReader(text.Body))
}
