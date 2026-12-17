package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/comments"
	"github.com/xypep/flowshelf/internal/markdown"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// commentDeletedText confirms a removed comment, as a toast.
const commentDeletedText = "Comment deleted."

// fromHTMX reports whether the request was sent by HTMX, which replaces
// part of the page with the answer instead of loading a new one.
func fromHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// commentView prepares one comment for the person looking at it.
func commentView(r *http.Request, c comments.Comment) templates.CommentView {
	who := subject(r)
	return templates.CommentView{
		ID: c.ID, EntryID: c.EntryID, AuthorName: c.AuthorName,
		CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
		BodyHTML:  markdown.RenderLight(c.Body),
		CanEdit:   authz.CanOn(who, authz.EditComment, c.AuthorID),
		CanDelete: authz.CanOn(who, authz.DeleteComment, c.AuthorID),
		CanReport: authz.Can(who, authz.ReportContent) && who.UserID != c.AuthorID,
	}
}

// commentsView prepares the thread of an entry. open is false while the
// entry is a draft.
func commentsView(r *http.Request, entryID int64, open bool, thread comments.Thread, form templates.CommentForm) templates.CommentsView {
	who := subject(r)
	view := templates.CommentsView{
		EntryID: entryID, Total: thread.Total, Earlier: thread.Earlier(), Form: form,
		Comments: make([]templates.CommentView, 0, len(thread.Comments)),
		CanPost:  open && authz.Can(who, authz.Comment),
		Closed:   !open,
	}
	if !who.SignedIn() {
		view.SignInURL = templates.LoginURL(templates.EntryURL(entryID))
	}
	for _, c := range thread.Comments {
		view.Comments = append(view.Comments, commentView(r, c))
	}
	return view
}

// commentIDs reads the entry and the comment a request is about.
func commentIDs(r *http.Request) (entryID, commentID int64) {
	return positiveID(chi.URLParam(r, "id")), positiveID(chi.URLParam(r, "comment"))
}

// commentFailed answers the errors every comment operation shares and
// reports whether there was one. A text that was refused is not among
// them: each form shows that in its own place.
func (s *Server) commentFailed(w http.ResponseWriter, r *http.Request, err error) bool {
	var refused validation.Errors
	switch {
	case err == nil, errors.As(err, &refused):
		return false
	case errors.Is(err, comments.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, comments.ErrForbidden):
		s.allow(w, r, false)
	default:
		s.serverError(w, r, "comment", err)
	}
	return true
}

// refusedText is the message for a comment text that was not accepted,
// "" when err is something else.
func refusedText(err error) string {
	var refused validation.Errors
	if !errors.As(err, &refused) {
		return ""
	}
	if message := refused[comments.BodyField]; message != "" {
		return message
	}
	return "This text cannot be saved."
}

func (s *Server) handleCommentCreate(w http.ResponseWriter, r *http.Request) {
	entryID, _ := commentIDs(r)
	body := r.PostFormValue("body")
	posted, err := s.comments.Post(r.Context(), subject(r), entryID, body)
	if s.commentFailed(w, r, err) {
		return
	}
	if problem := refusedText(err); problem != "" {
		form := templates.CommentForm{Body: body, Error: problem}
		if fromHTMX(r) {
			// Nothing joins the thread; only the form changes.
			s.render(w, r, http.StatusUnprocessableEntity, templates.CommentNewForm(s.page(r, ""), entryID, form, true))
			return
		}
		if entry, ok := s.loadEntry(w, r); ok {
			s.renderEntryPage(w, r, http.StatusUnprocessableEntity, entry, form, nil)
		}
		return
	}
	if !fromHTMX(r) {
		http.Redirect(w, r, templates.CommentPlace(entryID, posted.ID, false), http.StatusSeeOther)
		return
	}
	thread, err := s.comments.Of(r.Context(), subject(r), entryID, false)
	if s.commentFailed(w, r, err) {
		return
	}
	s.render(w, r, http.StatusOK, templates.CommentPosted(s.page(r, ""), commentView(r, posted), thread.Total))
}

// handleCommentShow is the address of one comment. A browser is sent to
// the comment on the page of its entry; HTMX gets the comment itself (the
// way back from the form that changes it).
func (s *Server) handleCommentShow(w http.ResponseWriter, r *http.Request) {
	entryID, id := commentIDs(r)
	comment, err := s.comments.Get(r.Context(), subject(r), entryID, id)
	if s.commentFailed(w, r, err) {
		return
	}
	if fromHTMX(r) {
		s.renderCommentAlone(w, r, comment)
		return
	}
	s.redirectToComment(w, r, comment)
}

// renderCommentAlone answers HTMX with a comment that takes the place of
// the form that changed it. The form held the keyboard focus; the comment
// takes it over, so it does not fall back to the top of the page.
func (s *Server) renderCommentAlone(w http.ResponseWriter, r *http.Request, comment comments.Comment) {
	view := commentView(r, comment)
	view.Focus = true
	s.render(w, r, http.StatusOK, templates.CommentItem(s.page(r, ""), view))
}

// redirectToComment sends the browser to a comment on its entry's page,
// with the older comments unfolded when it is one of them.
func (s *Server) redirectToComment(w http.ResponseWriter, r *http.Request, comment comments.Comment) {
	thread, err := s.comments.Of(r.Context(), subject(r), comment.EntryID, false)
	if s.commentFailed(w, r, err) {
		return
	}
	older := len(thread.Comments) > 0 && comment.ID < thread.Comments[0].ID
	http.Redirect(w, r, templates.CommentPlace(comment.EntryID, comment.ID, older), http.StatusSeeOther)
}

func (s *Server) handleCommentEdit(w http.ResponseWriter, r *http.Request) {
	entryID, id := commentIDs(r)
	comment, err := s.comments.Get(r.Context(), subject(r), entryID, id)
	if s.commentFailed(w, r, err) {
		return
	}
	if !s.allow(w, r, authz.CanOn(subject(r), authz.EditComment, comment.AuthorID)) {
		return
	}
	s.renderCommentForm(w, r, http.StatusOK, comment, templates.CommentForm{Body: comment.Body})
}

// renderCommentForm shows the form that changes a comment: in place of
// the comment for HTMX, on a page of its own otherwise.
func (s *Server) renderCommentForm(w http.ResponseWriter, r *http.Request, status int, comment comments.Comment, form templates.CommentForm) {
	view := commentView(r, comment)
	view.Editing, view.Form = true, form
	if fromHTMX(r) {
		s.render(w, r, status, templates.CommentItem(s.page(r, ""), view))
		return
	}
	entry, ok := s.loadEntry(w, r)
	if !ok {
		return
	}
	noIndex(w)
	crumbs := append(entryCrumbs(entry), templates.Crumb{Name: entry.Title, URL: templates.EntryURL(entry.ID)})
	s.render(w, r, status, templates.CommentEditPage(s.page(r, "Edit comment"), templates.CommentEditView{Crumbs: crumbs, Comment: view}))
}

func (s *Server) handleCommentUpdate(w http.ResponseWriter, r *http.Request) {
	entryID, id := commentIDs(r)
	body := r.PostFormValue("body")
	edited, err := s.comments.Edit(r.Context(), subject(r), entryID, id, body)
	if s.commentFailed(w, r, err) {
		return
	}
	if problem := refusedText(err); problem != "" {
		current, err := s.comments.Get(r.Context(), subject(r), entryID, id)
		if s.commentFailed(w, r, err) {
			return
		}
		s.renderCommentForm(w, r, http.StatusUnprocessableEntity, current, templates.CommentForm{Body: body, Error: problem})
		return
	}
	if fromHTMX(r) {
		s.renderCommentAlone(w, r, edited)
		return
	}
	s.redirectToComment(w, r, edited)
}

func (s *Server) handleCommentDelete(w http.ResponseWriter, r *http.Request) {
	entryID, id := commentIDs(r)
	if s.commentFailed(w, r, s.comments.Delete(r.Context(), subject(r), entryID, id)) {
		return
	}
	if !fromHTMX(r) {
		s.setFlash(w, "comment-deleted")
		http.Redirect(w, r, templates.EntryURL(entryID)+"#"+templates.CommentsID, http.StatusSeeOther)
		return
	}
	entry, err := s.entries.Visible(r.Context(), subject(r), entryID)
	if err != nil {
		s.serverError(w, r, "entry of the comment", err)
		return
	}
	thread, err := s.comments.Of(r.Context(), subject(r), entryID, false)
	if s.commentFailed(w, r, err) {
		return
	}
	view := commentsView(r, entryID, entry.Status == store.EntryPublished, thread, templates.CommentForm{})
	s.render(w, r, http.StatusOK, templates.CommentsChanged(s.page(r, ""), view, commentDeletedText))
}
