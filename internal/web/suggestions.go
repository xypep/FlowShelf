package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/suggestions"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// suggestionFailed answers the errors the suggestion handlers share and
// reports whether there was one. A refused form is not among them.
func (s *Server) suggestionFailed(w http.ResponseWriter, r *http.Request, id int64, err error) bool {
	var refused validation.Errors
	switch {
	case err == nil, errors.As(err, &refused):
		return false
	case errors.Is(err, suggestions.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, suggestions.ErrForbidden):
		s.allow(w, r, false)
	case errors.Is(err, suggestions.ErrClosed):
		// Somebody decided in the meantime; the page says how.
		s.redirectWithFlash(w, r, templates.SuggestionURL(id), "suggestion-closed")
	case errors.Is(err, suggestions.ErrTooMany):
		s.redirectWithFlash(w, r, templates.SuggestionsPath, "suggestion-too-many")
	default:
		s.serverError(w, r, "category suggestion", err)
	}
	return true
}

func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	view := templates.SuggestionsView{Decided: r.URL.Query().Get(templates.SuggestionsShow) == templates.SuggestionsDecided}
	found, err := s.suggestions.List(r.Context(), subject(r), view.Decided)
	if s.suggestionFailed(w, r, 0, err) {
		return
	}
	for _, item := range found {
		view.Rows = append(view.Rows, templates.SuggestionRow{
			ID: item.ID, Name: item.Name, Place: item.ParentPath, AuthorName: item.AuthorName,
			CreatedAt: item.CreatedAt, Replies: item.Replies, Status: string(item.Status), DecidedAt: item.DecidedAt,
		})
	}
	noIndex(w)
	s.render(w, r, http.StatusOK, templates.SuggestionsPage(s.pageWithFlash(w, r, "Category suggestions"), view))
}

// suggestionForm fills the form of a suggestion with the places the
// viewer can choose from.
func (s *Server) suggestionForm(r *http.Request, in suggestions.Input, problems validation.Errors) (templates.SuggestionForm, error) {
	form := templates.SuggestionForm{ParentID: in.ParentID, Name: in.Name, Reason: in.Reason, Errors: problems}
	places, err := s.suggestions.Places(r.Context(), subject(r))
	if err != nil {
		return form, err
	}
	known := in.ParentID == 0
	for _, place := range places {
		form.Places = append(form.Places, templates.CategoryOption{ID: place.ID, Label: place.Path})
		known = known || place.ID == in.ParentID
	}
	if !known {
		// A place from an old link: the form starts at the top level.
		form.ParentID = 0
	}
	return form, nil
}

func (s *Server) handleSuggestionNew(w http.ResponseWriter, r *http.Request) {
	form, err := s.suggestionForm(r, suggestions.Input{ParentID: positiveID(r.URL.Query().Get(templates.SuggestionParent))}, nil)
	if s.suggestionFailed(w, r, 0, err) {
		return
	}
	noIndex(w)
	s.render(w, r, http.StatusOK, templates.SuggestionNewPage(s.page(r, "Suggest category"), form))
}

func suggestionInput(r *http.Request) suggestions.Input {
	return suggestions.Input{
		ParentID: positiveID(r.PostFormValue(suggestions.ParentField)),
		Name:     r.PostFormValue(suggestions.NameField), Reason: r.PostFormValue(suggestions.ReasonField),
	}
}

func (s *Server) handleSuggestionCreate(w http.ResponseWriter, r *http.Request) {
	in := suggestionInput(r)
	id, err := s.suggestions.Create(r.Context(), subject(r), in)
	if s.suggestionFailed(w, r, 0, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		form, err := s.suggestionForm(r, in, problems)
		if s.suggestionFailed(w, r, 0, err) {
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, templates.SuggestionNewPage(s.page(r, "Suggest category"), form))
		return
	}
	s.redirectWithFlash(w, r, templates.SuggestionURL(id), "suggestion-sent")
}

// suggestionRefusal is a form of the suggestion page that was refused:
// the page comes back with what was typed and what is wrong with it.
type suggestionRefusal struct {
	reply    string
	accept   *suggestions.Input
	note     string
	problems validation.Errors
}

// suggestionPage renders one suggestion, after a refused form with that
// form as it was sent.
func (s *Server) suggestionPage(w http.ResponseWriter, r *http.Request, id int64, status int, refused suggestionRefusal) {
	who := subject(r)
	item, messages, err := s.suggestions.Get(r.Context(), who, id)
	if s.suggestionFailed(w, r, id, err) {
		return
	}
	view := templates.SuggestionView{
		ID: item.ID, Name: item.Name, Place: item.ParentPath, Reason: item.Reason,
		AuthorName: item.AuthorName, HasProfile: item.AuthorID != 0, CreatedAt: item.CreatedAt,
		Status: string(item.Status), CategoryURL: item.CategoryURL,
		DeciderName: item.DeciderName, DecidedAt: item.DecidedAt, Note: item.Note,
		Reply: refused.reply, ReplyError: refused.problems[suggestions.BodyField],
		CanDecide:   authz.Can(who, authz.ManageCategories),
		DeclineNote: refused.note, DeclineError: refused.problems[suggestions.NoteField],
	}
	canDelete := authz.Can(who, authz.ModerateContent)
	for _, m := range messages {
		reply := templates.SuggestionReply{ID: m.ID, AuthorName: m.AuthorName, HasProfile: m.AuthorID != 0, Body: m.Body, CreatedAt: m.CreatedAt}
		if canDelete {
			reply.DeleteURL = templates.SuggestionReplyDeleteURL(id, m.ID)
		}
		view.Replies = append(view.Replies, reply)
	}
	if view.CanDecide && view.Open() {
		accept, problems := suggestions.Input{ParentID: item.ParentID, Name: item.Name}, validation.Errors(nil)
		if refused.accept != nil {
			accept, problems = *refused.accept, refused.problems
		}
		view.Accept, err = s.suggestionForm(r, accept, problems)
		if s.suggestionFailed(w, r, id, err) {
			return
		}
	}
	noIndex(w)
	s.render(w, r, status, templates.SuggestionPage(s.pageWithFlash(w, r, item.Name), view))
}

func (s *Server) handleSuggestion(w http.ResponseWriter, r *http.Request) {
	s.suggestionPage(w, r, positiveID(chi.URLParam(r, "id")), http.StatusOK, suggestionRefusal{})
}

func (s *Server) handleSuggestionReply(w http.ResponseWriter, r *http.Request) {
	id, body := positiveID(chi.URLParam(r, "id")), r.PostFormValue(suggestions.BodyField)
	replyID, err := s.suggestions.Post(r.Context(), subject(r), id, body)
	if s.suggestionFailed(w, r, id, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		s.suggestionPage(w, r, id, http.StatusUnprocessableEntity, suggestionRefusal{reply: body, problems: problems})
		return
	}
	http.Redirect(w, r, templates.SuggestionReplyPlace(id, replyID), http.StatusSeeOther)
}

func (s *Server) handleSuggestionReplyDelete(w http.ResponseWriter, r *http.Request) {
	id := positiveID(chi.URLParam(r, "id"))
	err := s.suggestions.DeleteMessage(r.Context(), subject(r), id, positiveID(chi.URLParam(r, "reply")))
	if s.suggestionFailed(w, r, id, err) {
		return
	}
	s.redirectWithFlash(w, r, templates.SuggestionURL(id)+"#discussion", "suggestion-reply-deleted")
}

func (s *Server) handleSuggestionAccept(w http.ResponseWriter, r *http.Request) {
	id, in := positiveID(chi.URLParam(r, "id")), suggestionInput(r)
	_, err := s.suggestions.Accept(r.Context(), subject(r), id, in)
	if s.suggestionFailed(w, r, id, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		s.suggestionPage(w, r, id, http.StatusUnprocessableEntity, suggestionRefusal{accept: &in, problems: problems})
		return
	}
	s.redirectWithFlash(w, r, templates.SuggestionURL(id), "suggestion-accepted")
}

func (s *Server) handleSuggestionDecline(w http.ResponseWriter, r *http.Request) {
	id, note := positiveID(chi.URLParam(r, "id")), r.PostFormValue(suggestions.NoteField)
	err := s.suggestions.Decline(r.Context(), subject(r), id, note)
	if s.suggestionFailed(w, r, id, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		s.suggestionPage(w, r, id, http.StatusUnprocessableEntity, suggestionRefusal{note: note, problems: problems})
		return
	}
	s.redirectWithFlash(w, r, templates.SuggestionURL(id), "suggestion-declined")
}

func (s *Server) handleSuggestionDelete(w http.ResponseWriter, r *http.Request) {
	id := positiveID(chi.URLParam(r, "id"))
	if s.suggestionFailed(w, r, id, s.suggestions.Delete(r.Context(), subject(r), id)) {
		return
	}
	s.redirectWithFlash(w, r, templates.SuggestionsPath, "suggestion-deleted")
}

// openSuggestions is the number beside "Category suggestions" in the
// account menu of those who decide. A failure only costs the number.
func (s *Server) openSuggestions(r *http.Request, who authz.Subject) int {
	count, err := s.suggestions.CountOpen(r.Context(), who)
	if err != nil {
		s.log.Error("count open suggestions", "error", err)
		return 0
	}
	return count
}
