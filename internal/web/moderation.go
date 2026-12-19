package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/reports"
	"github.com/xypep/flowshelf/internal/validation"
	"github.com/xypep/flowshelf/web/templates"
)

// ---- Reporting -----------------------------------------------------------------

// reportTarget reads what a report request is about: the entry of the
// address, or a comment below it.
func reportTarget(r *http.Request) reports.Target {
	entryID := positiveID(chi.URLParam(r, "id"))
	if comment := chi.URLParam(r, "comment"); comment != "" {
		return reports.CommentTarget(entryID, positiveID(comment))
	}
	return reports.EntryTarget(entryID)
}

// reportPlace is where a member came from and returns to: the entry, or
// the comment in its thread.
func reportPlace(target reports.Target) string {
	if target.Kind == reports.KindComment {
		return templates.CommentPlace(target.EntryID, target.CommentID, true)
	}
	return templates.EntryURL(target.EntryID)
}

// reportFailed answers the errors both report handlers share and reports
// whether there was one. A form that was refused is not among them.
func (s *Server) reportFailed(w http.ResponseWriter, r *http.Request, target reports.Target, err error) bool {
	var refused validation.Errors
	switch {
	case err == nil, errors.As(err, &refused):
		return false
	case errors.Is(err, reports.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound)
	case errors.Is(err, reports.ErrForbidden), errors.Is(err, reports.ErrOwnContent):
		// One's own content has no report link; the address says no.
		s.allow(w, r, false)
	case errors.Is(err, reports.ErrDuplicate):
		s.redirectWithFlash(w, r, reportPlace(target), "report-duplicate")
	case errors.Is(err, reports.ErrTooMany):
		s.redirectWithFlash(w, r, reportPlace(target), "report-too-many")
	default:
		s.serverError(w, r, "report", err)
	}
	return true
}

func reportView(about reports.Subject, in reports.Input, problems validation.Errors) templates.ReportView {
	view := templates.ReportView{
		Comment: about.Kind == reports.KindComment,
		Back:    reportPlace(about.Target), Action: templates.EntryReportURL(about.EntryID),
		EntryTitle: about.EntryTitle, EntryURL: templates.EntryURL(about.EntryID),
		Label: about.Label, AuthorName: about.AuthorName,
		Note: in.Note, Errors: problems,
	}
	if view.Comment {
		view.Action = templates.CommentReportURL(about.EntryID, about.CommentID)
	}
	for _, option := range reports.ReasonsFor(about.Kind) {
		view.Reasons = append(view.Reasons, templates.ReportReason{
			Value: string(option.Reason), Label: option.Label, Checked: string(option.Reason) == in.Reason,
		})
	}
	return view
}

func (s *Server) handleReportForm(w http.ResponseWriter, r *http.Request) {
	target := reportTarget(r)
	about, err := s.reports.Describe(r.Context(), subject(r), target)
	if err == nil && about.AuthorID == subject(r).UserID {
		err = reports.ErrOwnContent
	}
	if s.reportFailed(w, r, target, err) {
		return
	}
	noIndex(w)
	s.render(w, r, http.StatusOK, templates.ReportPage(s.page(r, "Report"), reportView(about, reports.Input{}, nil)))
}

func (s *Server) handleReportCreate(w http.ResponseWriter, r *http.Request) {
	who, target := subject(r), reportTarget(r)
	in := reports.Input{Reason: r.PostFormValue(reports.ReasonField), Note: r.PostFormValue(reports.NoteField)}
	err := s.reports.File(r.Context(), who, target, in)
	if s.reportFailed(w, r, target, err) {
		return
	}
	var problems validation.Errors
	if errors.As(err, &problems) {
		about, err := s.reports.Describe(r.Context(), who, target)
		if s.reportFailed(w, r, target, err) {
			return
		}
		s.render(w, r, http.StatusUnprocessableEntity, templates.ReportPage(s.page(r, "Report"), reportView(about, in, problems)))
		return
	}
	s.redirectWithFlash(w, r, reportPlace(target), "report-sent")
}

// ---- The queue -------------------------------------------------------------------

func (s *Server) handleModeration(w http.ResponseWriter, r *http.Request) {
	who := subject(r)
	view := templates.ModerationView{Decided: r.URL.Query().Get(templates.ModerationShowParam) == templates.ModerationDecided}
	if view.Decided {
		records, err := s.reports.Closed(r.Context(), who)
		if err != nil {
			s.serverError(w, r, "load decided reports", err)
			return
		}
		view.Records = moderationRecords(records)
	} else {
		cases, err := s.reports.Open(r.Context(), who)
		if err != nil {
			s.serverError(w, r, "load moderation queue", err)
			return
		}
		view.Cases = moderationCases(cases)
	}
	s.render(w, r, http.StatusOK, templates.ModerationPage(s.pageWithFlash(w, r, "Moderation queue"), view))
}

func moderationCases(cases []reports.Case) []templates.ModerationCase {
	out := make([]templates.ModerationCase, 0, len(cases))
	for _, c := range cases {
		view := templates.ModerationCase{
			Comment: c.Kind == reports.KindComment, EntryID: c.EntryID, CommentID: c.CommentID,
			EntryTitle: c.EntryTitle, Excerpt: c.Excerpt, AuthorName: c.AuthorName, Hidden: c.Hidden,
		}
		for _, report := range c.Reports {
			view.Reports = append(view.Reports, templates.ModerationReport{
				ReporterName: report.ReporterName, Reason: report.Reason.Label(), Note: report.Note, CreatedAt: report.CreatedAt,
			})
		}
		out = append(out, view)
	}
	return out
}

func moderationRecords(records []reports.Record) []templates.ModerationRecord {
	out := make([]templates.ModerationRecord, 0, len(records))
	for _, record := range records {
		view := templates.ModerationRecord{
			Comment: record.Kind == reports.KindComment, Label: record.Label, AuthorName: record.AuthorName,
			ReporterName: record.ReporterName, Reason: record.Reason.Label(), Note: record.Note,
			Resolution: string(record.Resolution), ResolverName: record.ResolverName,
			At: record.ResolvedAt, Hidden: record.Hidden,
		}
		if view.At == 0 {
			view.At = record.CreatedAt
		}
		switch {
		case record.EntryID == 0:
		case view.Comment && record.CommentID != 0:
			view.URL = templates.CommentPlace(record.EntryID, record.CommentID, true)
		case !view.Comment:
			view.URL = templates.EntryURL(record.EntryID)
		}
		out = append(out, view)
	}
	return out
}

// moderationFlash names the message after a decision.
var moderationFlash = map[reports.Action]string{
	reports.Hide: "moderation-hidden", reports.Delete: "moderation-deleted", reports.Dismiss: "moderation-dismissed",
}

// handleModerationResolve carries out one decision of the queue. The
// route is open to moderators only; the service checks the right again
// together with what the moderator may see.
func (s *Server) handleModerationResolve(w http.ResponseWriter, r *http.Request) {
	target := reports.Target{
		Kind:    reports.Kind(r.PostFormValue("kind")),
		EntryID: positiveID(r.PostFormValue("entry")), CommentID: positiveID(r.PostFormValue("comment")),
	}
	action := reports.Action(r.PostFormValue("action"))
	err := s.reports.Resolve(r.Context(), subject(r), target, action)
	flash := moderationFlash[action]
	switch {
	case errors.Is(err, reports.ErrNotFound), errors.Is(err, reports.ErrNothingOpen):
		// Somebody else was faster, or the content is gone: the queue
		// the moderator returns to no longer shows the case.
		flash = "moderation-stale"
	case errors.Is(err, reports.ErrForbidden):
		s.allow(w, r, false)
		return
	case errors.Is(err, reports.ErrUnsupported):
		s.renderError(w, r, http.StatusBadRequest)
		return
	case err != nil:
		s.serverError(w, r, "resolve report", err)
		return
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, templates.ModerationPath, http.StatusSeeOther)
}

// handleEntryHide takes an entry out of sight or restores it, from the
// entry itself. The route is open to moderators only.
func (s *Server) handleEntryHide(w http.ResponseWriter, r *http.Request) {
	s.setEntryMark(w, r, entryMark{
		what: "set hidden",
		set: func(r *http.Request, id int64, on bool) error {
			return s.reports.SetHidden(r.Context(), subject(r), id, on)
		},
		onFlash: "entry-hidden", offFlash: "entry-restored",
	})
}

// openReports is the number beside "Moderation queue" in the account
// menu. A failure only costs the number, not the page.
func (s *Server) openReports(r *http.Request, who authz.Subject) int {
	count, err := s.reports.CountOpen(r.Context(), who)
	if err != nil {
		s.log.Error("count open reports", "error", err)
		return 0
	}
	return count
}
