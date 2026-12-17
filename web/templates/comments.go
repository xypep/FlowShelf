package templates

import (
	"strconv"
	"time"
)

// CommentsAllParam asks an entry page for all comments instead of the
// latest ones.
const (
	CommentsAllParam = "comments"
	CommentsAllValue = "all"
)

// Element ids of the comments section. Answers to HTMX requests replace
// these elements, so templates and handlers share the names.
const (
	CommentsID     = "comments"
	CommentListID  = "comment-list"
	CommentCountID = "comment-count"
	CommentFormID  = "comment-form"
	CommentNoneID  = "comments-none"
)

// CommentBodyMax is the longest comment the form accepts, in characters.
// It mirrors comments.BodyMaxLen; a test keeps the two equal.
const CommentBodyMax = 2000

// CommentsURL is where a new comment on an entry is sent.
func CommentsURL(entryID int64) string { return EntryURL(entryID) + "/comments" }

// CommentURL is the address of one comment: it leads to the comment on
// the page of its entry, and is where a changed text is sent.
func CommentURL(entryID, id int64) string {
	return CommentsURL(entryID) + "/" + strconv.FormatInt(id, 10)
}

// CommentEditURL is the address of the form that changes a comment.
func CommentEditURL(entryID, id int64) string { return CommentURL(entryID, id) + "/edit" }

// CommentDeleteURL is where the request to remove a comment is sent.
func CommentDeleteURL(entryID, id int64) string { return CommentURL(entryID, id) + "/delete" }

// CommentAnchor is the id of a comment's element.
func CommentAnchor(id int64) string { return "comment-" + strconv.FormatInt(id, 10) }

// CommentPlace is the address of the entry page at a comment. all asks
// for the whole thread, for a comment that is not among the latest.
func CommentPlace(entryID, id int64, all bool) string {
	return entryComments(entryID, all) + "#" + CommentAnchor(id)
}

// AllCommentsURL is the entry page with every comment shown.
func AllCommentsURL(entryID int64) string {
	return entryComments(entryID, true) + "#" + CommentsID
}

func entryComments(entryID int64, all bool) string {
	if all {
		return EntryURL(entryID) + "?" + CommentsAllParam + "=" + CommentsAllValue
	}
	return EntryURL(entryID)
}

// CommentForm is the state of a form that writes or changes a comment.
type CommentForm struct {
	// Body is what was typed, kept when the text was refused.
	Body string
	// Error says what is wrong with it.
	Error string
}

// CommentView is one comment as shown on a page.
type CommentView struct {
	ID         int64
	EntryID    int64
	AuthorName string
	CreatedAt  int64
	// EditedAt is 0 for a comment that was never changed.
	EditedAt int64
	// BodyHTML is sanitised, see markdown.RenderLight.
	BodyHTML string
	// CanEdit and CanDelete say what the reader may do with it.
	CanEdit   bool
	CanDelete bool
	// CanReport offers the link to the report form: to members, for
	// comments of others.
	CanReport bool
	// Editing shows Form in place of the text.
	Editing bool
	Form    CommentForm
	// Focus hands the keyboard focus to the comment's first control. It
	// is set when the comment takes the place of the form that changed
	// it, whose buttons held the focus and are gone.
	Focus bool
}

// Anchor is the id of the comment's element.
func (c CommentView) Anchor() string { return CommentAnchor(c.ID) }

// When says how long ago the comment was written.
func (c CommentView) When() string { return RelativeTime(c.CreatedAt, time.Now()) }

// FieldID is the id of the text field while the comment is edited.
func (c CommentView) FieldID() string { return c.Anchor() + "-body" }

// CommentsView is the comments section of an entry page.
type CommentsView struct {
	EntryID  int64
	Comments []CommentView
	// Total counts all comments of the entry, Earlier those older ones
	// that are not shown.
	Total   int
	Earlier int
	// CanPost says whether the reader gets the form. A visitor without an
	// account is offered to sign in instead (SignInURL); nobody writes
	// below a draft (Closed).
	CanPost   bool
	SignInURL string
	Closed    bool
	Form      CommentForm
}

// EarlierLabel names the link that shows the older comments.
func (v CommentsView) EarlierLabel() string {
	if v.Earlier == 1 {
		return "Show 1 earlier comment"
	}
	return "Show " + strconv.Itoa(v.Earlier) + " earlier comments"
}

// CommentEditView is the page that changes one comment.
type CommentEditView struct {
	// Crumbs lead to the entry the comment belongs to.
	Crumbs  []Crumb
	Comment CommentView
}

// describedBy joins the ids of the texts that explain a field.
func describedBy(hint string, errorID string, hasError bool) string {
	if hasError {
		return hint + " " + errorID
	}
	return hint
}
