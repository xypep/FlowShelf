package templates

import (
	"strconv"
	"time"
)

// Paths of the moderation pages.
const (
	ModerationPath        = "/moderation"
	ModerationResolvePath = "/moderation/resolve"
	// ModerationShowParam switches the page from the queue to the record
	// of what was decided.
	ModerationShowParam = "show"
	ModerationDecided   = "decided"
	// ReportNoteMax is the longest explanation of a report.
	ReportNoteMax = 500
)

// ModerationDecidedURL is the record of what was decided.
func ModerationDecidedURL() string {
	return ModerationPath + "?" + ModerationShowParam + "=" + ModerationDecided
}

// EntryReportURL is the form that reports an entry.
func EntryReportURL(entryID int64) string { return EntryURL(entryID) + "/report" }

// CommentReportURL is the form that reports a comment.
func CommentReportURL(entryID, id int64) string { return CommentURL(entryID, id) + "/report" }

// EntryHideURL is where a moderator hides an entry and restores it.
func EntryHideURL(entryID int64) string { return EntryURL(entryID) + "/hide" }

// HideSwitch is the moderator's switch that takes an entry out of sight.
func HideSwitch(entryID int64, hidden bool) *EntrySwitch {
	s := &EntrySwitch{
		ID: "hide-button", URL: EntryHideURL(entryID), On: hidden,
		Set: "Hide entry", Remove: "Restore entry", Icon: IconEyeOff(),
	}
	if hidden {
		s.Icon = IconEye()
	}
	return s
}

// ReportReason is one reason a report form offers.
type ReportReason struct {
	Value   string
	Label   string
	Checked bool
}

// ReportView is the form that reports an entry or a comment.
type ReportView struct {
	// Comment says that a comment is reported, not the entry itself.
	Comment bool
	// Action is where the form goes, Back where "Cancel" leads.
	Action string
	Back   string
	// EntryTitle and EntryURL name the entry (the one the comment
	// stands under).
	EntryTitle string
	EntryURL   string
	// Label is the title of the entry or the start of the comment.
	Label      string
	AuthorName string
	Reasons    []ReportReason
	Note       string
	Errors     map[string]string
}

// What names the reported content in headings and buttons.
func (v ReportView) What() string {
	if v.Comment {
		return "comment"
	}
	return "entry"
}

// ModerationReport is one member's report inside a case.
type ModerationReport struct {
	// ReporterName is empty when the account is gone.
	ReporterName string
	Reason       string
	Note         string
	CreatedAt    int64
}

// When says how long ago the report came in.
func (r ModerationReport) When() string { return RelativeTime(r.CreatedAt, time.Now()) }

// ModerationCase is a piece of content with the open reports on it.
type ModerationCase struct {
	Comment    bool
	EntryID    int64
	CommentID  int64
	EntryTitle string
	// Excerpt is the text of a reported comment, shortened.
	Excerpt    string
	AuthorName string
	// Hidden says that the entry is out of sight already.
	Hidden  bool
	Reports []ModerationReport
}

// What names the content in buttons: "entry" or "comment".
func (c ModerationCase) What() string {
	if c.Comment {
		return "comment"
	}
	return "entry"
}

// URL leads to the content.
func (c ModerationCase) URL() string {
	if c.Comment {
		return CommentPlace(c.EntryID, c.CommentID, true)
	}
	return EntryURL(c.EntryID)
}

// Anchor is the id of the case on the page.
func (c ModerationCase) Anchor() string {
	if c.Comment {
		return "case-comment-" + strconv.FormatInt(c.CommentID, 10)
	}
	return "case-entry-" + strconv.FormatInt(c.EntryID, 10)
}

// Kind is the value the forms of the case send.
func (c ModerationCase) Kind() string { return c.What() }

// CountLabel words the number of reports: "1 report", "3 reports".
func (c ModerationCase) CountLabel() string {
	if len(c.Reports) == 1 {
		return "1 report"
	}
	return strconv.Itoa(len(c.Reports)) + " reports"
}

// DismissLabel names the button that closes the reports.
func (c ModerationCase) DismissLabel() string {
	if len(c.Reports) == 1 {
		return "Dismiss report"
	}
	return "Dismiss reports"
}

// DeleteQuestion asks before the content is removed for good.
func (c ModerationCase) DeleteQuestion() string {
	if c.Comment {
		return "Remove this comment for good?"
	}
	return "Remove this entry with its files and comments for good?"
}

// ModerationRecord is a report that is no longer open.
type ModerationRecord struct {
	Comment bool
	// URL leads to the content; empty once it is gone.
	URL          string
	Label        string
	AuthorName   string
	ReporterName string
	Reason       string
	Note         string
	// Resolution is hidden, deleted, dismissed or removed (gone without
	// a decision).
	Resolution   string
	ResolverName string
	// At is when it was decided; for "removed", when it was reported.
	At int64
	// Hidden says that the entry is out of sight right now.
	Hidden bool
}

// What names the kind of content.
func (r ModerationRecord) What() string {
	if r.Comment {
		return "Comment"
	}
	return "Entry"
}

// Line says in one line whose content it was and what was said about it.
func (r ModerationRecord) Line() string {
	line := r.What()
	if r.AuthorName != "" {
		line += " by " + r.AuthorName
	}
	line += " · " + r.Reason
	if r.ReporterName != "" {
		line += ", reported by " + r.ReporterName
	}
	return line
}

// Outcome words how the report ended.
func (r ModerationRecord) Outcome() string {
	switch r.Resolution {
	case "hidden":
		return "Hidden"
	case "deleted":
		return "Deleted"
	case "dismissed":
		return "Dismissed"
	}
	return "Removed by its author"
}

// OutcomeClass is the badge of the outcome: what was taken away stands
// out, a dismissed report does not.
func (r ModerationRecord) OutcomeClass() string {
	switch r.Resolution {
	case "hidden":
		return "badge badge-warning"
	case "deleted":
		return "badge badge-danger"
	}
	return "badge"
}

// When says how long ago it was decided.
func (r ModerationRecord) When() string { return RelativeTime(r.At, time.Now()) }

// ModerationView is the moderation page: the queue or the record.
type ModerationView struct {
	// Decided shows the record instead of the queue.
	Decided bool
	Cases   []ModerationCase
	Records []ModerationRecord
}
