// Package reports holds the rules of moderation: members report entries
// and comments that should not be there, moderators work the reports off
// by hiding or deleting the content, or by dismissing the report.
//
// Every operation takes the acting subject. What a subject cannot see
// cannot be reported by them, and a moderator only gets reports about
// content in categories they may see.
package reports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/comments"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

const (
	// NoteMaxLen is the longest explanation of a report, in characters.
	NoteMaxLen = 500
	// MaxOpenPerMember is how many reports of one member may wait for a
	// moderator at a time. It keeps one account from flooding the queue.
	MaxOpenPerMember = 10
	// labelMaxLen is how much of a comment a report quotes to name it.
	labelMaxLen = 120
	// ReasonField and NoteField name the form fields in validation errors.
	ReasonField = "reason"
	NoteField   = "note"
	// queueMax and recordMax bound what one page loads.
	queueMax  = 500
	recordMax = 100
)

// Errors returned by the service. Content the subject may not see is
// reported as ErrNotFound, like the content itself.
var (
	ErrNotFound   = errors.New("reported content not found")
	ErrForbidden  = errors.New("not allowed to do this with reports")
	ErrOwnContent = errors.New("own content cannot be reported")
	// ErrDuplicate means the member has an open report on this content.
	ErrDuplicate = errors.New("already reported")
	ErrTooMany   = errors.New("too many open reports")
	// ErrNothingOpen means there is no open report on the content (any
	// more): somebody else has decided, or the content is gone.
	ErrNothingOpen = errors.New("no open report on this content")
	// ErrUnsupported means the action does not exist for this content.
	ErrUnsupported = errors.New("action not available for this content")
)

// Kind is what a report is about.
type Kind string

const (
	KindEntry   Kind = "entry"
	KindComment Kind = "comment"
)

// Reason is why something was reported.
type Reason string

// The reasons a member can choose from.
const (
	ReasonSpam      Reason = "spam"
	ReasonOffensive Reason = "offensive"
	ReasonHarmful   Reason = "harmful"
	ReasonCopyright Reason = "copyright"
	ReasonBroken    Reason = "broken"
	ReasonOther     Reason = "other"
)

// ReasonOption is a reason with its wording.
type ReasonOption struct {
	Reason Reason
	Label  string
	// entryOnly reasons are about files and make no sense for a comment.
	entryOnly bool
}

var reasons = []ReasonOption{
	{ReasonSpam, "Spam or advertising", false},
	{ReasonOffensive, "Offensive or harassing", false},
	{ReasonHarmful, "Harmful or unsafe files", true},
	{ReasonCopyright, "Copyright or license problem", true},
	{ReasonBroken, "Broken, wrong or misleading", true},
	{ReasonOther, "Something else", false},
}

// ReasonsFor lists the reasons that apply to a kind of content.
func ReasonsFor(kind Kind) []ReasonOption {
	var out []ReasonOption
	for _, option := range reasons {
		if kind == KindEntry || !option.entryOnly {
			out = append(out, option)
		}
	}
	return out
}

// Label is the wording of a reason; the key itself for an unknown one.
func (r Reason) Label() string {
	for _, option := range reasons {
		if option.Reason == r {
			return option.Label
		}
	}
	return string(r)
}

// Action is what a moderator decides about reported content.
type Action string

const (
	// Hide takes an entry out of sight; it can be restored.
	Hide Action = "hide"
	// Delete removes the content for good.
	Delete Action = "delete"
	// Dismiss closes the reports and leaves the content alone.
	Dismiss Action = "dismiss"
)

// Resolution is how a report ended.
type Resolution string

const (
	Hidden    Resolution = "hidden"
	Deleted   Resolution = "deleted"
	Dismissed Resolution = "dismissed"
	// Removed is not stored: it is what an open report counts as once
	// its content is gone by other means (the owner deleted it).
	Removed Resolution = "removed"
)

// Target names a piece of content: an entry, or a comment below one.
type Target struct {
	Kind      Kind
	EntryID   int64
	CommentID int64 // 0 for an entry
}

// EntryTarget and CommentTarget build targets.
func EntryTarget(entryID int64) Target { return Target{Kind: KindEntry, EntryID: entryID} }

// CommentTarget names a comment below an entry.
func CommentTarget(entryID, commentID int64) Target {
	return Target{Kind: KindComment, EntryID: entryID, CommentID: commentID}
}

// Input is a filled-in report form.
type Input struct {
	Reason string
	Note   string
}

// Subject describes reported content the way a report form shows it.
type Subject struct {
	Target
	// Label is the title of the entry or the start of the comment.
	Label      string
	EntryTitle string
	AuthorID   int64
	AuthorName string
	categoryID int64
}

// Report is one member's report inside a case.
type Report struct {
	ID int64
	// ReporterName is empty when the account is gone.
	ReporterName string
	Reason       Reason
	Note         string
	CreatedAt    int64
}

// Case is a piece of content with the open reports on it.
type Case struct {
	Target
	EntryTitle string
	// Excerpt is the text of a reported comment, shortened.
	Excerpt    string
	AuthorName string
	// Hidden says that the entry is out of sight already.
	Hidden bool
	// Reports are in the order they came in.
	Reports []Report
}

// Record is a report that is no longer open.
type Record struct {
	Report
	Kind Kind
	// EntryID is 0 once the entry is gone; CommentID likewise.
	EntryID    int64
	CommentID  int64
	Label      string
	AuthorName string
	Resolution Resolution
	// ResolverName is empty for Removed and when the account is gone.
	ResolverName string
	// ResolvedAt is 0 for Removed.
	ResolvedAt int64
	// Hidden says that the entry is out of sight right now.
	Hidden bool
}

// Service files reports and works them off.
type Service struct {
	db       *sql.DB
	q        *store.Queries
	entries  *entries.Service
	comments *comments.Service
	now      func() time.Time
}

// NewService returns a Service. entries and comments decide who sees
// what, and carry out what a moderator decides.
func NewService(conn *sql.DB, entries *entries.Service, comments *comments.Service) *Service {
	return &Service{db: conn, q: store.New(conn), entries: entries, comments: comments, now: time.Now}
}

// Describe returns the content a subject wants to report, if they may
// see it.
func (s *Service) Describe(ctx context.Context, subject authz.Subject, target Target) (Subject, error) {
	entry, err := s.entries.Visible(ctx, subject, target.EntryID)
	if errors.Is(err, entries.ErrNotFound) {
		return Subject{}, ErrNotFound
	}
	if err != nil {
		return Subject{}, err
	}
	out := Subject{Target: target, EntryTitle: entry.Title, categoryID: entry.CategoryID}
	switch target.Kind {
	case KindEntry:
		if target.CommentID != 0 {
			return Subject{}, ErrNotFound
		}
		out.Label, out.AuthorID = entry.Title, entry.OwnerID
		owner, err := s.q.GetUser(ctx, entry.OwnerID)
		if err != nil {
			return Subject{}, fmt.Errorf("load owner of reported entry: %w", err)
		}
		out.AuthorName = owner.Username
	case KindComment:
		comment, err := s.comments.Get(ctx, subject, target.EntryID, target.CommentID)
		if errors.Is(err, comments.ErrNotFound) {
			return Subject{}, ErrNotFound
		}
		if err != nil {
			return Subject{}, err
		}
		out.Label, out.AuthorID, out.AuthorName = excerpt(comment.Body, labelMaxLen), comment.AuthorID, comment.AuthorName
	default:
		return Subject{}, ErrNotFound
	}
	return out, nil
}

// File stores a member's report. Problems with the form come back as
// validation.Errors.
func (s *Service) File(ctx context.Context, subject authz.Subject, target Target, in Input) error {
	if !authz.Can(subject, authz.ReportContent) {
		return ErrForbidden
	}
	about, err := s.Describe(ctx, subject, target)
	if err != nil {
		return err
	}
	if about.AuthorID == subject.UserID {
		return ErrOwnContent
	}
	reason, note, err := clean(target.Kind, in)
	if err != nil {
		return err
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		same, err := q.CountOpenReportsOn(ctx, store.CountOpenReportsOnParams{
			ReporterID: &subject.UserID, Kind: string(target.Kind), EntryID: &target.EntryID, CommentID: &target.CommentID,
		})
		if err != nil {
			return fmt.Errorf("look for an earlier report: %w", err)
		}
		if same > 0 {
			return ErrDuplicate
		}
		waiting, err := q.CountOpenReportsBy(ctx, &subject.UserID)
		if err != nil {
			return fmt.Errorf("count open reports: %w", err)
		}
		if waiting >= MaxOpenPerMember {
			return ErrTooMany
		}
		params := store.CreateReportParams{
			Kind: string(target.Kind), EntryID: &target.EntryID, CategoryID: &about.categoryID,
			Label: about.Label, AuthorName: about.AuthorName, ReporterID: &subject.UserID,
			Reason: string(reason), Note: note, Now: s.now().Unix(),
		}
		if target.Kind == KindComment {
			params.CommentID = &target.CommentID
		}
		if _, err := q.CreateReport(ctx, params); err != nil {
			return fmt.Errorf("store report: %w", err)
		}
		return nil
	})
}

// clean checks a report form.
func clean(kind Kind, in Input) (Reason, string, error) {
	errs := validation.Errors{}
	reason := Reason("")
	for _, option := range ReasonsFor(kind) {
		if string(option.Reason) == in.Reason {
			reason = option.Reason
		}
	}
	if reason == "" {
		errs.Add(ReasonField, "Choose what is wrong.")
	}
	note := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, strings.ReplaceAll(in.Note, "\r\n", "\n"))
	note = strings.TrimSpace(note)
	switch {
	case utf8.RuneCountInString(note) > NoteMaxLen:
		errs.Add(NoteField, fmt.Sprintf("Keep it to %d characters; this has %d.", NoteMaxLen, utf8.RuneCountInString(note)))
	case note == "" && reason == ReasonOther:
		errs.Add(NoteField, "Say in a few words what is wrong.")
	}
	return reason, note, errs.OrNil()
}

// excerpt shortens a text to one line of at most max characters.
func excerpt(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max-1]) + "…"
}

// sight is the set of categories a moderator may see; nil means all.
type sight map[int64]bool

func (s sight) covers(categoryID int64) bool { return s == nil || s[categoryID] }

// sightOf loads what the subject may see. Admins see every category and
// need no tree for that.
func (s *Service) sightOf(ctx context.Context, subject authz.Subject) (sight, error) {
	if subject.Level >= authz.Admin {
		return nil, nil
	}
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return nil, err
	}
	out := sight{}
	for _, id := range tree.VisibleIDs(subject) {
		out[id] = true
	}
	return out, nil
}

// Open returns the queue: content with open reports that the subject may
// see, the longest waiting first.
func (s *Service) Open(ctx context.Context, subject authz.Subject) ([]Case, error) {
	if !authz.Can(subject, authz.ModerateContent) {
		return nil, ErrForbidden
	}
	seen, err := s.sightOf(ctx, subject)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.kind, r.entry_id, COALESCE(r.comment_id, 0), r.reason, r.note, r.created_at,
		       e.title, e.category_id, e.hidden_at IS NOT NULL, eo.username,
		       COALESCE(c.body, ''), COALESCE(ca.username, ''), COALESCE(ru.username, '')
		FROM reports r
		JOIN entries e ON e.id = r.entry_id
		JOIN users eo ON eo.id = e.owner_id
		LEFT JOIN comments c ON c.id = r.comment_id
		LEFT JOIN users ca ON ca.id = c.author_id
		LEFT JOIN users ru ON ru.id = r.reporter_id
		WHERE r.status = 'open' AND (r.kind = 'entry' OR c.id IS NOT NULL)
		ORDER BY r.created_at, r.id
		LIMIT ?`, queueMax)
	if err != nil {
		return nil, fmt.Errorf("list open reports: %w", err)
	}
	defer rows.Close()
	var cases []Case
	index := map[Target]int{}
	for rows.Next() {
		var (
			report                     Report
			target                     Target
			title, owner, body, author string
			categoryID                 int64
			hidden                     bool
		)
		if err := rows.Scan(&report.ID, &target.Kind, &target.EntryID, &target.CommentID, &report.Reason, &report.Note,
			&report.CreatedAt, &title, &categoryID, &hidden, &owner, &body, &author, &report.ReporterName); err != nil {
			return nil, fmt.Errorf("read open report: %w", err)
		}
		if !seen.covers(categoryID) {
			continue
		}
		i, known := index[target]
		if !known {
			i = len(cases)
			index[target] = i
			c := Case{Target: target, EntryTitle: title, AuthorName: owner, Hidden: hidden}
			if target.Kind == KindComment {
				c.Excerpt, c.AuthorName = excerpt(body, 2*labelMaxLen), author
			}
			cases = append(cases, c)
		}
		cases[i].Reports = append(cases[i].Reports, report)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list open reports: %w", err)
	}
	return cases, nil
}

// CountOpen is the number of cases waiting for the subject; 0 for
// someone who does not moderate.
func (s *Service) CountOpen(ctx context.Context, subject authz.Subject) (int, error) {
	if !authz.Can(subject, authz.ModerateContent) {
		return 0, nil
	}
	seen, err := s.sightOf(ctx, subject)
	if err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT r.kind, r.entry_id, COALESCE(r.comment_id, 0), e.category_id
		FROM reports r
		JOIN entries e ON e.id = r.entry_id
		LEFT JOIN comments c ON c.id = r.comment_id
		WHERE r.status = 'open' AND (r.kind = 'entry' OR c.id IS NOT NULL)
		LIMIT ?`, queueMax)
	if err != nil {
		return 0, fmt.Errorf("count open reports: %w", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var target Target
		var categoryID int64
		if err := rows.Scan(&target.Kind, &target.EntryID, &target.CommentID, &categoryID); err != nil {
			return 0, fmt.Errorf("read open report: %w", err)
		}
		if seen.covers(categoryID) {
			count++
		}
	}
	return count, rows.Err()
}

// Closed returns the record of what was decided, latest first. Reports
// whose content is gone without a decision count as closed too.
func (s *Service) Closed(ctx context.Context, subject authz.Subject) ([]Record, error) {
	if !authz.Can(subject, authz.ModerateContent) {
		return nil, ErrForbidden
	}
	seen, err := s.sightOf(ctx, subject)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.kind, COALESCE(e.id, 0), COALESCE(c.id, 0), r.label, r.author_name, r.reason, r.note, r.created_at,
		       COALESCE(r.resolution, ''), COALESCE(r.resolved_at, 0),
		       COALESCE(e.category_id, r.category_id, 0), e.hidden_at IS NOT NULL,
		       COALESCE(ru.username, ''), COALESCE(mu.username, '')
		FROM reports r
		LEFT JOIN entries e ON e.id = r.entry_id
		LEFT JOIN comments c ON c.id = r.comment_id
		LEFT JOIN users ru ON ru.id = r.reporter_id
		LEFT JOIN users mu ON mu.id = r.resolved_by
		WHERE r.status = 'resolved' OR e.id IS NULL OR (r.kind = 'comment' AND c.id IS NULL)
		ORDER BY COALESCE(r.resolved_at, r.created_at) DESC, r.id DESC
		LIMIT ?`, recordMax)
	if err != nil {
		return nil, fmt.Errorf("list closed reports: %w", err)
	}
	defer rows.Close()
	var records []Record
	for rows.Next() {
		var record Record
		var categoryID int64
		if err := rows.Scan(&record.ID, &record.Kind, &record.EntryID, &record.CommentID, &record.Label, &record.AuthorName,
			&record.Reason, &record.Note, &record.CreatedAt, &record.Resolution, &record.ResolvedAt,
			&categoryID, &record.Hidden, &record.ReporterName, &record.ResolverName); err != nil {
			return nil, fmt.Errorf("read closed report: %w", err)
		}
		// A category that is gone cannot be checked any more: such
		// records are for admins.
		if seen != nil && (categoryID == 0 || !seen[categoryID]) {
			continue
		}
		if record.Resolution == "" {
			record.Resolution = Removed
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list closed reports: %w", err)
	}
	return records, nil
}

// Resolve carries out what a moderator decides about reported content
// and closes every open report on it.
func (s *Service) Resolve(ctx context.Context, subject authz.Subject, target Target, action Action) error {
	if !authz.Can(subject, authz.ModerateContent) {
		return ErrForbidden
	}
	if _, err := s.Describe(ctx, subject, target); err != nil {
		return err
	}
	var resolution Resolution
	switch {
	case action == Hide && target.Kind == KindEntry:
		resolution = Hidden
	case action == Delete:
		resolution = Deleted
	case action == Dismiss:
		resolution = Dismissed
	default:
		return ErrUnsupported
	}
	// The reports are looked up before the content goes: deleting it
	// cuts their link to it.
	open, err := s.openIDs(ctx, target)
	if err != nil {
		return err
	}
	if len(open) == 0 {
		return ErrNothingOpen
	}
	if err := s.act(ctx, subject, target, action); err != nil {
		return err
	}
	return s.closeReports(ctx, subject, open, resolution)
}

// SetHidden hides an entry or restores it, outside of the queue: from
// the entry itself or from the record. Hiding closes the open reports
// on the entry, like the same decision in the queue.
func (s *Service) SetHidden(ctx context.Context, subject authz.Subject, entryID int64, on bool) error {
	target := EntryTarget(entryID)
	var open []int64
	if on {
		var err error
		if open, err = s.openIDs(ctx, target); err != nil {
			return err
		}
	}
	if err := translate(s.entries.SetHidden(ctx, subject, entryID, on)); err != nil {
		return err
	}
	return s.closeReports(ctx, subject, open, Hidden)
}

func (s *Service) openIDs(ctx context.Context, target Target) ([]int64, error) {
	ids, err := s.q.ListOpenReportIDs(ctx, store.ListOpenReportIDsParams{
		Kind: string(target.Kind), EntryID: &target.EntryID, CommentID: &target.CommentID,
	})
	if err != nil {
		return nil, fmt.Errorf("list open reports of the content: %w", err)
	}
	return ids, nil
}

// act changes the content; the services behind it check the rights of
// the subject once more.
func (s *Service) act(ctx context.Context, subject authz.Subject, target Target, action Action) error {
	switch {
	case action == Hide:
		return translate(s.entries.SetHidden(ctx, subject, target.EntryID, true))
	case action == Delete && target.Kind == KindEntry:
		return translate(s.entries.Delete(ctx, subject, target.EntryID))
	case action == Delete:
		return translate(s.comments.Delete(ctx, subject, target.EntryID, target.CommentID))
	}
	return nil
}

func (s *Service) closeReports(ctx context.Context, subject authz.Subject, ids []int64, resolution Resolution) error {
	if len(ids) == 0 {
		return nil
	}
	now := s.now().Unix()
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		for _, id := range ids {
			err := q.ResolveReport(ctx, store.ResolveReportParams{
				ID: id, Resolution: ptr(string(resolution)), ResolvedBy: &subject.UserID, Now: &now,
			})
			if err != nil {
				return fmt.Errorf("close report: %w", err)
			}
		}
		return nil
	})
}

// translate turns the errors of the content services into this package's.
func translate(err error) error {
	switch {
	case errors.Is(err, entries.ErrNotFound), errors.Is(err, comments.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, entries.ErrForbidden), errors.Is(err, comments.ErrForbidden):
		return ErrForbidden
	}
	return err
}

func ptr[T any](v T) *T { return &v }
