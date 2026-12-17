package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/markdown"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// versionViews prepares the versions of an entry for its pages, newest
// first. The changelog is Markdown, sanitised like the description.
func versionViews(e entries.Entry) []templates.EntryVersion {
	views := make([]templates.EntryVersion, 0, len(e.Versions))
	for i, version := range e.Versions {
		view := templates.EntryVersion{
			ID: version.ID, Label: version.Label, CreatedAt: version.CreatedAt,
			ChangelogHTML: markdown.Render(version.Changelog),
			Size:          version.Size(), Current: i == 0,
		}
		for _, file := range version.Files {
			view.Files = append(view.Files, templates.EntryFile{
				Name: file.Name, Size: file.Size, Downloads: file.Downloads,
				URL: templates.EntryFileURL(e.ID, file.ID, file.Name),
			})
		}
		for _, text := range version.Texts {
			view.Texts = append(view.Texts, templates.EntryTextLink{
				Name: text.Name(), Size: text.Size, URL: templates.EntryTextURL(e.ID, text.ID),
			})
		}
		views = append(views, view)
	}
	return views
}

// versionInput reads the submitted form for a new version.
func versionInput(r *http.Request) entries.VersionInput {
	in := entries.VersionInput{
		Label:     r.PostFormValue("version"),
		Changelog: r.PostFormValue("changelog"),
		Uploads:   r.PostForm["upload"],
	}
	for _, raw := range r.PostForm["keep"] {
		if id := positiveID(raw); id != 0 {
			in.Keep = append(in.Keep, id)
		}
	}
	for _, raw := range r.PostForm["keep_text"] {
		if id := positiveID(raw); id != 0 {
			in.KeepTexts = append(in.KeepTexts, id)
		}
	}
	if body := r.PostFormValue("text_body"); body != "" || r.PostFormValue("text_title") != "" {
		in.Texts = []entries.TextInput{{Title: r.PostFormValue("text_title"), Format: r.PostFormValue("text_format"), Body: body}}
	}
	return in
}

// versionTextsForm builds the text contents part of the version form.
func versionTextsForm(entry entries.Entry, node *categories.Node, in entries.VersionInput, errs validation.Errors) templates.EntryTextsForm {
	keeping := map[int64]bool{}
	for _, id := range in.KeepTexts {
		keeping[id] = true
	}
	form := templates.EntryTextsForm{
		EntryID: entry.ID, Allowed: node != nil && node.TextsAllowed(), Errors: errs, Format: entries.FormatBlueprint,
	}
	if len(in.Texts) > 0 {
		form.Title, form.Format, form.Body = in.Texts[0].Title, in.Texts[0].Format, in.Texts[0].Body
	}
	for _, text := range entry.Texts {
		form.Texts = append(form.Texts, templates.EntryFormText{
			ID: text.ID, Name: text.Name(), Kind: entries.FormatName(text.Format), Size: text.Size, Remove: !keeping[text.ID],
		})
	}
	return form
}

// renderVersionForm shows the form for a new version of the entry.
func (s *Server) renderVersionForm(w http.ResponseWriter, r *http.Request, status int, entry entries.Entry, in entries.VersionInput, errs validation.Errors) {
	who := subject(r)
	form := templates.VersionForm{
		EntryID: entry.ID, EntryTitle: entry.Title, CategoryID: entry.CategoryID,
		KeepVersions: entry.KeepVersions,
		Label:        in.Label, Changelog: in.Changelog,
		Uploads: s.stagedUploads(r, uploads.KindFile, in.Uploads),
		Errors:  errs,
	}
	keeping := map[int64]bool{}
	for _, id := range in.Keep {
		keeping[id] = true
	}
	if len(entry.Versions) > 0 {
		form.Current = entry.Versions[0].Label
	}
	for _, file := range entry.Files {
		form.Files = append(form.Files, templates.VersionFormFile{ID: file.ID, Name: file.Name, Size: file.Size, Keep: keeping[file.ID]})
	}
	tree, err := s.categories.Tree(r.Context())
	if err != nil {
		s.serverError(w, r, "load categories", err)
		return
	}
	form.Texts = versionTextsForm(entry, tree.ByID(entry.CategoryID), in, errs)
	if form.Upload, err = s.uploadHint(r.Context(), tree, who, entry.CategoryID); err != nil {
		s.serverError(w, r, "load upload rules", err)
		return
	}
	if form.Storage, err = s.storageLine(r.Context(), who); err != nil {
		s.serverError(w, r, "load storage use", err)
		return
	}
	s.render(w, r, status, templates.VersionFormPage(s.pageWithFlash(w, r, "New version"), form))
}

func (s *Server) handleVersionNew(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.editableEntry(w, r)
	if !ok {
		return
	}
	// The form starts with every file of the current version kept: what
	// is not replaced or unticked moves on to the new version.
	var in entries.VersionInput
	for _, file := range entry.Files {
		in.Keep = append(in.Keep, file.ID)
	}
	for _, text := range entry.Texts {
		in.KeepTexts = append(in.KeepTexts, text.ID)
	}
	s.renderVersionForm(w, r, http.StatusOK, entry, in, nil)
}

func (s *Server) handleVersionCreate(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.editableEntry(w, r)
	if !ok {
		return
	}
	in := versionInput(r)
	err := s.entries.AddVersion(r.Context(), subject(r), entry.ID, in)
	var problems validation.Errors
	switch {
	case errors.As(err, &problems):
		s.renderVersionForm(w, r, http.StatusUnprocessableEntity, entry, in, problems)
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, entries.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "add version", err)
	default:
		s.redirectWithFlash(w, r, templates.EntryURL(entry.ID), "version-added")
	}
}

func (s *Server) handleVersionDelete(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.editableEntry(w, r)
	if !ok {
		return
	}
	err := s.entries.DeleteVersion(r.Context(), subject(r), entry.ID, positiveID(chi.URLParam(r, "version")))
	switch {
	case errors.Is(err, entries.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, entries.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden)
	case err != nil:
		s.serverError(w, r, "delete version", err)
	default:
		s.redirectWithFlash(w, r, templates.EntryEditURL(entry.ID), "version-deleted")
	}
}
