// Package comments holds the rules for what members write below an entry:
// who may read, write, change and remove a comment.
//
// Every operation takes the acting subject and first asks whether that
// subject may see the entry at all; an entry that is hidden from someone
// has no comments for them either.
package comments

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

const (
	// BodyMaxLen is the longest comment, in characters.
	BodyMaxLen = 2000
	// LatestCount is how many comments a page shows unless asked for all.
	LatestCount = 30
	// BodyField names the comment text in validation errors.
	BodyField = "body"
)

// Errors returned by the service. A comment on an entry the subject may
// not see is reported as ErrNotFound, like the entry itself.
var (
	ErrNotFound  = errors.New("comment not found")
	ErrForbidden = errors.New("not allowed to do this with the comment")
)

// Comment is one comment with the name of who wrote it.
type Comment struct {
	ID         int64
	EntryID    int64
	AuthorID   int64
	AuthorName string
	// Body is the text as typed; render it with markdown.RenderLight.
	Body      string
	CreatedAt int64
	// EditedAt is 0 for a comment that was never changed.
	EditedAt int64
}

// Thread is what a page shows of the comments of an entry.
type Thread struct {
	// Comments are in the order they were written.
	Comments []Comment
	// Total counts all comments of the entry; Comments holds the latest
	// of them unless all were asked for.
	Total int
}

// Earlier is the number of older comments that are not in Comments.
func (t Thread) Earlier() int { return t.Total - len(t.Comments) }

// Service reads and writes comments.
type Service struct {
	db      *sql.DB
	q       *store.Queries
	entries *entries.Service
	now     func() time.Time
}

// NewService returns a Service; entries decides who sees which entry.
func NewService(conn *sql.DB, entries *entries.Service) *Service {
	return &Service{db: conn, q: store.New(conn), entries: entries, now: time.Now}
}

// Of returns the comments of an entry the subject may see: the latest
// ones, or all of them.
func (s *Service) Of(ctx context.Context, subject authz.Subject, entryID int64, all bool) (Thread, error) {
	if _, err := s.entry(ctx, subject, entryID); err != nil {
		return Thread{}, err
	}
	total, err := s.q.CountComments(ctx, entryID)
	if err != nil {
		return Thread{}, fmt.Errorf("count comments: %w", err)
	}
	limit := int64(LatestCount)
	if all {
		limit = total
	}
	rows, err := s.q.ListLatestComments(ctx, store.ListLatestCommentsParams{EntryID: entryID, MaxRows: limit})
	if err != nil {
		return Thread{}, fmt.Errorf("list comments: %w", err)
	}
	thread := Thread{Total: int(total), Comments: make([]Comment, 0, len(rows))}
	for _, row := range rows {
		thread.Comments = append(thread.Comments, Comment{
			ID: row.ID, EntryID: row.EntryID, AuthorID: row.AuthorID, AuthorName: row.AuthorName,
			Body: row.Body, CreatedAt: row.CreatedAt, EditedAt: unixOrZero(row.EditedAt),
		})
	}
	slices.Reverse(thread.Comments)
	return thread, nil
}

// Get returns one comment of an entry the subject may see.
func (s *Service) Get(ctx context.Context, subject authz.Subject, entryID, id int64) (Comment, error) {
	if _, err := s.entry(ctx, subject, entryID); err != nil {
		return Comment{}, err
	}
	return load(ctx, s.q, entryID, id)
}

// Post adds a comment by the subject. Problems with the text come back
// as validation.Errors.
func (s *Service) Post(ctx context.Context, subject authz.Subject, entryID int64, body string) (Comment, error) {
	entry, err := s.entry(ctx, subject, entryID)
	if err != nil {
		return Comment{}, err
	}
	// A draft is not up for discussion yet: nobody but its owner and the
	// staff can see it.
	if !authz.Can(subject, authz.Comment) || entry.Status != store.EntryPublished {
		return Comment{}, ErrForbidden
	}
	body, err = clean(body)
	if err != nil {
		return Comment{}, err
	}
	id, err := s.q.CreateComment(ctx, store.CreateCommentParams{
		EntryID: entryID, AuthorID: subject.UserID, Body: body, Now: s.now().Unix(),
	})
	if err != nil {
		return Comment{}, fmt.Errorf("store comment: %w", err)
	}
	return load(ctx, s.q, entryID, id)
}

// Edit replaces the text of a comment. Only its author may do that.
func (s *Service) Edit(ctx context.Context, subject authz.Subject, entryID, id int64, body string) (Comment, error) {
	if _, err := s.entry(ctx, subject, entryID); err != nil {
		return Comment{}, err
	}
	var edited Comment
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		current, err := load(ctx, q, entryID, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.EditComment, current.AuthorID) {
			return ErrForbidden
		}
		text, err := clean(body)
		if err != nil {
			return err
		}
		if text != current.Body {
			if err := q.UpdateComment(ctx, store.UpdateCommentParams{Body: text, Now: ptr(s.now().Unix()), ID: id, EntryID: entryID}); err != nil {
				return fmt.Errorf("update comment: %w", err)
			}
		}
		edited, err = load(ctx, q, entryID, id)
		return err
	})
	return edited, err
}

// Delete removes a comment: its author may, and whoever moderates.
func (s *Service) Delete(ctx context.Context, subject authz.Subject, entryID, id int64) error {
	if _, err := s.entry(ctx, subject, entryID); err != nil {
		return err
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		current, err := load(ctx, q, entryID, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.DeleteComment, current.AuthorID) {
			return ErrForbidden
		}
		if _, err := q.DeleteComment(ctx, store.DeleteCommentParams{ID: id, EntryID: entryID}); err != nil {
			return fmt.Errorf("delete comment: %w", err)
		}
		return nil
	})
}

// entry applies the viewing rule of the entry the comments belong to.
func (s *Service) entry(ctx context.Context, subject authz.Subject, entryID int64) (store.Entry, error) {
	entry, err := s.entries.Visible(ctx, subject, entryID)
	if errors.Is(err, entries.ErrNotFound) {
		return store.Entry{}, ErrNotFound
	}
	return entry, err
}

func load(ctx context.Context, q *store.Queries, entryID, id int64) (Comment, error) {
	row, err := q.GetComment(ctx, store.GetCommentParams{ID: id, EntryID: entryID})
	if errors.Is(err, sql.ErrNoRows) {
		return Comment{}, ErrNotFound
	}
	if err != nil {
		return Comment{}, fmt.Errorf("load comment: %w", err)
	}
	return Comment{
		ID: row.ID, EntryID: row.EntryID, AuthorID: row.AuthorID, AuthorName: row.AuthorName,
		Body: row.Body, CreatedAt: row.CreatedAt, EditedAt: unixOrZero(row.EditedAt),
	}, nil
}

// clean normalises what was typed and says what is wrong with it.
func clean(body string) (string, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, body)
	body = strings.TrimSpace(body)
	errs := validation.Errors{}
	switch {
	case body == "":
		errs.Add(BodyField, "Write something before you post.")
	case utf8.RuneCountInString(body) > BodyMaxLen:
		errs.Add(BodyField, fmt.Sprintf("Keep it to %d characters; this has %d.", BodyMaxLen, utf8.RuneCountInString(body)))
	}
	return body, errs.OrNil()
}

func unixOrZero(t *int64) int64 {
	if t == nil {
		return 0
	}
	return *t
}

func ptr[T any](v T) *T { return &v }
