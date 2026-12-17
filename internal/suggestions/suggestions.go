// Package suggestions lets members propose categories, talk a proposal
// over in a small thread, and lets an admin accept or decline it. Only
// admins create categories; this is how everybody else asks for one.
package suggestions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

const (
	// ReasonMaxLen limits what a member writes about their suggestion.
	ReasonMaxLen = 500
	// MessageMaxLen limits one reply in the discussion.
	MessageMaxLen = 1000
	// NoteMaxLen limits the word an admin adds when declining.
	NoteMaxLen = 300
	// MaxOpenPerMember is how many undecided suggestions one member can
	// have at a time, so nobody fills the list alone.
	MaxOpenPerMember = 5
	// MaxMessages keeps the discussion of one suggestion small.
	MaxMessages = 100
	// decidedLimit is how far back the list of decided suggestions goes.
	decidedLimit = 100
)

// Form field names, shared with the templates.
const (
	NameField   = "name"
	ParentField = "parent"
	ReasonField = "reason"
	BodyField   = "body"
	NoteField   = "note"
)

var (
	// ErrNotFound: no such suggestion or reply, or the subject may not
	// see the category it belongs under.
	ErrNotFound = errors.New("suggestions: not found")
	// ErrForbidden: the subject may not do this.
	ErrForbidden = errors.New("suggestions: not allowed")
	// ErrTooMany: the member has too many suggestions waiting.
	ErrTooMany = errors.New("suggestions: too many open suggestions")
	// ErrClosed: the suggestion is decided; nothing changes any more.
	ErrClosed = errors.New("suggestions: already decided")
)

// Status says where a suggestion stands.
type Status string

const (
	Open     Status = "open"
	Accepted Status = "accepted"
	Declined Status = "declined"
)

// Input is what a member fills in, and what an admin confirms when
// accepting. ParentID 0 means the top level.
type Input struct {
	ParentID int64
	Name     string
	Reason   string
}

// Suggestion is one proposed category.
type Suggestion struct {
	ID int64
	// ParentID is the category it should go under, 0 for the top level;
	// ParentPath names the way there ("Games / Minecraft").
	ParentID   int64
	ParentPath string
	Name       string
	Reason     string
	// AuthorID is 0 once the account is gone; the name stays.
	AuthorID   int64
	AuthorName string
	Status     Status
	// CategoryURL leads to the category an accepted suggestion became,
	// "" when there is none (any more).
	CategoryURL string
	DeciderName string
	DecidedAt   int64
	Note        string
	CreatedAt   int64
	// Replies counts the messages of the discussion.
	Replies int
}

// Message is one reply in the discussion of a suggestion.
type Message struct {
	ID         int64
	AuthorID   int64
	AuthorName string
	Body       string
	CreatedAt  int64
}

// Place is a category a suggestion can go under.
type Place struct {
	ID   int64
	Path string // "Games / Minecraft"
}

// Service stores suggestions and carries out what an admin decides.
type Service struct {
	db         *sql.DB
	q          *store.Queries
	categories *categories.Service
	now        func() time.Time
}

// NewService returns a Service. categories creates what is accepted.
func NewService(conn *sql.DB, categories *categories.Service) *Service {
	return &Service{db: conn, q: store.New(conn), categories: categories, now: time.Now}
}

// Places lists the categories the subject can suggest something under,
// in the order of the tree.
func (s *Service) Places(ctx context.Context, subject authz.Subject) ([]Place, error) {
	if !authz.Can(subject, authz.SuggestCategory) {
		return nil, ErrForbidden
	}
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		return nil, err
	}
	var places []Place
	for _, node := range categories.Visible(tree.Flat(), subject) {
		places = append(places, Place{ID: node.ID, Path: pathOf(node)})
	}
	return places, nil
}

// Create stores a member's suggestion and returns its number. Problems
// with the form come back as validation.Errors.
func (s *Service) Create(ctx context.Context, subject authz.Subject, in Input) (int64, error) {
	if !authz.Can(subject, authz.SuggestCategory) {
		return 0, ErrForbidden
	}
	var id int64
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		tree, err := categories.LoadTree(ctx, s.q.WithTx(tx))
		if err != nil {
			return err
		}
		clean, err := s.check(ctx, tx, tree, subject, in)
		if err != nil {
			return err
		}
		var waiting int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM category_suggestions WHERE author_id = ? AND status = 'open'`, subject.UserID,
		).Scan(&waiting); err != nil {
			return fmt.Errorf("count open suggestions: %w", err)
		}
		if waiting >= MaxOpenPerMember {
			return ErrTooMany
		}
		author, err := s.q.WithTx(tx).GetUser(ctx, subject.UserID)
		if err != nil {
			return fmt.Errorf("load author of suggestion: %w", err)
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO category_suggestions (parent_id, name, reason, author_id, author_name, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			nullID(clean.ParentID), clean.Name, clean.Reason, subject.UserID, author.Username, s.now().Unix())
		if err != nil {
			return fmt.Errorf("insert suggestion: %w", err)
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// check cleans a member's form and holds it against the tree as the
// member sees it: a category they cannot see is not given away by an
// error message. (What really clashes, the admin learns when accepting.)
func (s *Service) check(ctx context.Context, tx *sql.Tx, tree *categories.Tree, subject authz.Subject, in Input) (Input, error) {
	errs := validation.Errors{}
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	in.Reason = strings.TrimSpace(strings.ReplaceAll(in.Reason, "\r\n", "\n"))

	siblings := tree.Roots()
	if in.ParentID != 0 {
		parent := tree.ByID(in.ParentID)
		if parent == nil || !authz.CanSee(subject, parent.Audience) {
			errs.Add(ParentField, "Choose a category from the list.")
		} else {
			siblings = parent.Children
		}
	}
	switch {
	case in.Name == "":
		errs.Add(NameField, "Enter a name for the category.")
	case utf8.RuneCountInString(in.Name) > categories.NameMaxLen:
		errs.Add(NameField, fmt.Sprintf("Use at most %d characters.", categories.NameMaxLen))
	case errs[ParentField] == "":
		taken, err := s.taken(ctx, tx, subject, siblings, in)
		if err != nil {
			return in, err
		}
		if taken != "" {
			errs.Add(NameField, taken)
		}
	}
	switch {
	case in.Reason == "":
		errs.Add(ReasonField, "Say what would go in there.")
	case utf8.RuneCountInString(in.Reason) > ReasonMaxLen:
		errs.Add(ReasonField, fmt.Sprintf("Use at most %d characters.", ReasonMaxLen))
	}
	return in, errs.OrNil()
}

// taken says why a name cannot be suggested at this place, "" if it can.
func (s *Service) taken(ctx context.Context, tx *sql.Tx, subject authz.Subject, siblings []*categories.Node, in Input) (string, error) {
	slug := categories.Slugify(in.Name)
	for _, sibling := range categories.Visible(siblings, subject) {
		if strings.EqualFold(sibling.Name, in.Name) || (slug != "" && sibling.Slug == slug) {
			return "This category already exists.", nil
		}
	}
	var same int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM category_suggestions
		WHERE status = 'open' AND COALESCE(parent_id, 0) = ? AND name = ? COLLATE NOCASE`, in.ParentID, in.Name,
	).Scan(&same)
	if err != nil {
		return "", fmt.Errorf("look for the same suggestion: %w", err)
	}
	if same > 0 {
		return "This was already suggested. Join the discussion there.", nil
	}
	return "", nil
}

// List returns the open suggestions, newest first, or the decided ones,
// latest decision first. A suggestion below a category the subject may
// not see is left out.
func (s *Service) List(ctx context.Context, subject authz.Subject, decided bool) ([]Suggestion, error) {
	if !authz.Can(subject, authz.SuggestCategory) {
		return nil, ErrForbidden
	}
	where, order := `s.status = 'open'`, `s.created_at DESC, s.id DESC`
	if decided {
		where, order = `s.status <> 'open'`, `s.decided_at DESC, s.id DESC LIMIT `+fmt.Sprint(decidedLimit)
	}
	return s.load(ctx, subject, where+` ORDER BY `+order)
}

// Get returns one suggestion with its discussion, oldest reply first.
func (s *Service) Get(ctx context.Context, subject authz.Subject, id int64) (Suggestion, []Message, error) {
	if !authz.Can(subject, authz.SuggestCategory) {
		return Suggestion{}, nil, ErrForbidden
	}
	found, err := s.load(ctx, subject, `s.id = ?`, id)
	if err != nil {
		return Suggestion{}, nil, err
	}
	if len(found) == 0 {
		return Suggestion{}, nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, COALESCE(author_id, 0), author_name, body, created_at
		FROM category_suggestion_messages WHERE suggestion_id = ? ORDER BY id`, id)
	if err != nil {
		return Suggestion{}, nil, fmt.Errorf("list replies: %w", err)
	}
	defer rows.Close()
	var messages []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.AuthorID, &m.AuthorName, &m.Body, &m.CreatedAt); err != nil {
			return Suggestion{}, nil, fmt.Errorf("read reply: %w", err)
		}
		messages = append(messages, m)
	}
	return found[0], messages, rows.Err()
}

// load reads the suggestions a condition selects and drops those the
// subject may not see.
func (s *Service) load(ctx context.Context, subject authz.Subject, condition string, args ...any) ([]Suggestion, error) {
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id, COALESCE(s.parent_id, 0), s.name, s.reason, COALESCE(s.author_id, 0), s.author_name,
			s.status, COALESCE(s.category_id, 0), s.decider_name, COALESCE(s.decided_at, 0), s.decision_note, s.created_at,
			(SELECT COUNT(*) FROM category_suggestion_messages m WHERE m.suggestion_id = s.id)
		FROM category_suggestions s WHERE `+condition, args...)
	if err != nil {
		return nil, fmt.Errorf("list suggestions: %w", err)
	}
	defer rows.Close()
	out := []Suggestion{}
	for rows.Next() {
		var item Suggestion
		var categoryID int64
		if err := rows.Scan(&item.ID, &item.ParentID, &item.Name, &item.Reason, &item.AuthorID, &item.AuthorName,
			&item.Status, &categoryID, &item.DeciderName, &item.DecidedAt, &item.Note, &item.CreatedAt, &item.Replies); err != nil {
			return nil, fmt.Errorf("read suggestion: %w", err)
		}
		if item.ParentID != 0 {
			parent := tree.ByID(item.ParentID)
			if parent == nil || !authz.CanSee(subject, parent.Audience) {
				continue
			}
			item.ParentPath = pathOf(parent)
		}
		// The category it became may have got rules of its own since.
		if made := tree.ByID(categoryID); made != nil && authz.CanSee(subject, made.Audience) {
			item.CategoryURL = made.URL()
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// CountOpen is the number of suggestions waiting for a decision, for
// those who decide; 0 for everybody else.
func (s *Service) CountOpen(ctx context.Context, subject authz.Subject) (int, error) {
	if !authz.Can(subject, authz.ManageCategories) {
		return 0, nil
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM category_suggestions WHERE status = 'open'`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count open suggestions: %w", err)
	}
	return count, nil
}

// Post adds a reply to the discussion of an open suggestion and returns
// its number. Problems with the text come back as validation.Errors.
func (s *Service) Post(ctx context.Context, subject authz.Subject, id int64, body string) (int64, error) {
	suggestion, _, err := s.Get(ctx, subject, id)
	if err != nil {
		return 0, err
	}
	if suggestion.Status != Open {
		return 0, ErrClosed
	}
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	switch {
	case body == "":
		return 0, validation.Errors{BodyField: "Write a reply first."}
	case utf8.RuneCountInString(body) > MessageMaxLen:
		return 0, validation.Errors{BodyField: fmt.Sprintf("Use at most %d characters.", MessageMaxLen)}
	case suggestion.Replies >= MaxMessages:
		return 0, validation.Errors{BodyField: "This discussion is full. An admin will decide soon."}
	}
	author, err := s.q.GetUser(ctx, subject.UserID)
	if err != nil {
		return 0, fmt.Errorf("load author of reply: %w", err)
	}
	// Only an open suggestion takes a reply: a decision made a moment
	// ago closes the thread for this one as well.
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO category_suggestion_messages (suggestion_id, author_id, author_name, body, created_at)
		SELECT id, ?, ?, ?, ? FROM category_suggestions WHERE id = ? AND status = 'open'`,
		subject.UserID, author.Username, body, s.now().Unix(), id)
	if err != nil {
		return 0, fmt.Errorf("insert reply: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrClosed
	}
	return res.LastInsertId()
}

// DeleteMessage removes a reply. That is for moderators: the discussion
// is small, and nobody rewrites what they said in it.
func (s *Service) DeleteMessage(ctx context.Context, subject authz.Subject, id, messageID int64) error {
	if !authz.Can(subject, authz.ModerateContent) {
		return ErrForbidden
	}
	if _, _, err := s.Get(ctx, subject, id); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM category_suggestion_messages WHERE id = ? AND suggestion_id = ?`, messageID, id)
	if err != nil {
		return fmt.Errorf("delete reply: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Accept creates the category and closes the suggestion, both or
// neither. The admin confirms name and place, and may change them; the
// new category takes the rules of the one above it. Problems with name
// or place come back as validation.Errors.
func (s *Service) Accept(ctx context.Context, subject authz.Subject, id int64, in Input) (store.Category, error) {
	if !authz.Can(subject, authz.ManageCategories) {
		return store.Category{}, ErrForbidden
	}
	var created store.Category
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.stillOpen(ctx, tx, id); err != nil {
			return err
		}
		var err error
		created, err = s.categories.CreateIn(ctx, tx, categories.Params{
			ParentID: nullID(in.ParentID), Name: in.Name, Visibility: store.CategoryInherit,
		})
		if err != nil {
			return formErrors(err)
		}
		return s.decide(ctx, tx, subject, id, Accepted, "", &created.ID)
	})
	return created, err
}

// formErrors words the problems of the category form for the two fields
// an admin sees when accepting: the address is made from the name.
func formErrors(err error) error {
	var problems validation.Errors
	if !errors.As(err, &problems) {
		return err
	}
	out := validation.Errors{}
	if problems["name"] != "" {
		out.Add(NameField, problems["name"])
	} else if problems["slug"] != "" {
		out.Add(NameField, "A category with this name already exists at this place.")
	}
	if problems["parent"] != "" {
		out.Add(ParentField, problems["parent"])
	}
	if len(out) == 0 {
		return err
	}
	return out
}

// Decline closes a suggestion without a category. The note is optional;
// a note that is too long comes back as validation.Errors.
func (s *Service) Decline(ctx context.Context, subject authz.Subject, id int64, note string) error {
	if !authz.Can(subject, authz.ManageCategories) {
		return ErrForbidden
	}
	note = strings.Join(strings.Fields(note), " ")
	if utf8.RuneCountInString(note) > NoteMaxLen {
		return validation.Errors{NoteField: fmt.Sprintf("Use at most %d characters.", NoteMaxLen)}
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.stillOpen(ctx, tx, id); err != nil {
			return err
		}
		return s.decide(ctx, tx, subject, id, Declined, note, nil)
	})
}

// Delete removes a suggestion with its discussion, decided or not: for
// what should not stay in the list at all.
func (s *Service) Delete(ctx context.Context, subject authz.Subject, id int64) error {
	if !authz.Can(subject, authz.ManageCategories) {
		return ErrForbidden
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM category_suggestions WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete suggestion: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) stillOpen(ctx context.Context, tx *sql.Tx, id int64) error {
	var status Status
	err := tx.QueryRowContext(ctx, `SELECT status FROM category_suggestions WHERE id = ?`, id).Scan(&status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return fmt.Errorf("load suggestion: %w", err)
	case status != Open:
		return ErrClosed
	}
	return nil
}

func (s *Service) decide(ctx context.Context, tx *sql.Tx, subject authz.Subject, id int64, status Status, note string, categoryID *int64) error {
	decider, err := s.q.WithTx(tx).GetUser(ctx, subject.UserID)
	if err != nil {
		return fmt.Errorf("load who decides: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE category_suggestions SET status = ?, category_id = ?, decided_by = ?, decider_name = ?, decided_at = ?, decision_note = ?
		WHERE id = ? AND status = 'open'`,
		string(status), categoryID, subject.UserID, decider.Username, s.now().Unix(), note, id)
	if err != nil {
		return fmt.Errorf("close suggestion: %w", err)
	}
	return nil
}

// pathOf names the way to a category: "Games / Minecraft".
func pathOf(node *categories.Node) string {
	var names []string
	for _, ancestor := range node.Ancestors() {
		names = append(names, ancestor.Name)
	}
	return strings.Join(append(names, node.Name), " / ")
}

// nullID stores "none" as NULL.
func nullID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}
