// Package collections holds the rules for the lists of entries members put
// together: who may see, change and remove a collection.
//
// A collection is private (only its owner sees it, not even an admin) or
// public. Which entries of a collection someone gets listed is not decided
// here but by package entries, like for every listing: a public collection
// never shows an entry to someone who may not see it.
package collections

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
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Limits for what people may enter and keep.
const (
	NameMaxLen        = 80
	DescriptionMaxLen = 500
	// MaxPerMember is the number of collections one member can have,
	// MaxEntries the number of entries in one collection.
	MaxPerMember = 100
	MaxEntries   = 1000
)

// Names of the form fields in validation errors.
const (
	NameField        = "name"
	DescriptionField = "description"
)

// Errors returned by the service. A collection the subject may not see is
// reported as ErrNotFound, so its existence is not revealed.
var (
	ErrNotFound  = errors.New("collection not found")
	ErrForbidden = errors.New("not allowed to do this with the collection")
	// ErrFull means the collection cannot take another entry.
	ErrFull = errors.New("collection is full")
)

// Collection is one collection with the name of its owner.
type Collection struct {
	ID          int64
	OwnerID     int64
	OwnerName   string
	Name        string
	Description string
	Public      bool
	CreatedAt   int64
	UpdatedAt   int64
}

// Input is what the form of a collection sends.
type Input struct {
	Name        string
	Description string
	Public      bool
}

// Service reads and writes collections.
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

// canSee is the viewing rule: a public collection is for everybody who
// may look around, a private one for its owner alone.
func canSee(subject authz.Subject, c Collection) bool {
	return c.Public || (subject.SignedIn() && subject.UserID == c.OwnerID)
}

// Get returns a collection the subject may see.
func (s *Service) Get(ctx context.Context, subject authz.Subject, id int64) (Collection, error) {
	return visible(ctx, s.q, subject, id)
}

func visible(ctx context.Context, q *store.Queries, subject authz.Subject, id int64) (Collection, error) {
	row, err := q.GetCollection(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Collection{}, ErrNotFound
	}
	if err != nil {
		return Collection{}, fmt.Errorf("load collection: %w", err)
	}
	c := fromRow(row)
	if !canSee(subject, c) {
		return Collection{}, ErrNotFound
	}
	return c, nil
}

func fromRow(row store.GetCollectionRow) Collection {
	return Collection{
		ID: row.ID, OwnerID: row.OwnerID, OwnerName: row.OwnerName, Name: row.Name,
		Description: row.Description, Public: row.Public, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

// Own lists the subject's collections, the one changed last first.
func (s *Service) Own(ctx context.Context, subject authz.Subject) ([]Collection, error) {
	if !subject.SignedIn() {
		return nil, nil
	}
	rows, err := s.q.ListCollectionsOfOwner(ctx, subject.UserID)
	if err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}
	list := make([]Collection, 0, len(rows))
	for _, row := range rows {
		list = append(list, fromRow(store.GetCollectionRow(row)))
	}
	return list, nil
}

// PublicOf lists the collections a member shares with everybody. It is
// the same list for every reader, the owner included.
func (s *Service) PublicOf(ctx context.Context, ownerID int64) ([]Collection, error) {
	rows, err := s.q.ListPublicCollectionsOfOwner(ctx, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list public collections: %w", err)
	}
	list := make([]Collection, 0, len(rows))
	for _, row := range rows {
		list = append(list, fromRow(store.GetCollectionRow(row)))
	}
	return list, nil
}

// Create adds a collection for the subject. Problems with the input come
// back as validation.Errors.
func (s *Service) Create(ctx context.Context, subject authz.Subject, in Input) (int64, error) {
	if !authz.Can(subject, authz.CreateCollection) {
		return 0, ErrForbidden
	}
	in, errs := clean(in)
	var id int64
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		count, err := q.CountCollectionsOfOwner(ctx, subject.UserID)
		if err != nil {
			return fmt.Errorf("count collections: %w", err)
		}
		if count >= MaxPerMember {
			errs.Add(NameField, fmt.Sprintf("You have %d collections, which is the most one account can keep. Delete one first.", MaxPerMember))
		}
		if err := errs.OrNil(); err != nil {
			return err
		}
		now := s.now().Unix()
		id, err = q.CreateCollection(ctx, store.CreateCollectionParams{
			OwnerID: subject.UserID, Name: in.Name, Description: in.Description, Public: in.Public, Now: now,
		})
		return nameTaken(err, "store collection")
	})
	return id, err
}

// Update changes name, description and visibility. Only the owner may.
func (s *Service) Update(ctx context.Context, subject authz.Subject, id int64, in Input) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		current, err := visible(ctx, q, subject, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.EditCollection, current.OwnerID) {
			return ErrForbidden
		}
		in, errs := clean(in)
		if err := errs.OrNil(); err != nil {
			return err
		}
		err = q.UpdateCollection(ctx, store.UpdateCollectionParams{
			Name: in.Name, Description: in.Description, Public: in.Public, Now: s.now().Unix(), ID: id,
		})
		return nameTaken(err, "update collection")
	})
}

// Delete removes a collection (not the entries in it): its owner may, and
// whoever moderates may remove one they can see.
func (s *Service) Delete(ctx context.Context, subject authz.Subject, id int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		current, err := visible(ctx, q, subject, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.DeleteCollection, current.OwnerID) {
			return ErrForbidden
		}
		if _, err := q.DeleteCollection(ctx, id); err != nil {
			return fmt.Errorf("delete collection: %w", err)
		}
		return nil
	})
}

// SetEntry puts an entry into a collection of the subject, or takes it
// out. Doing either twice changes nothing. Only entries the subject can
// open go in; taking out is always possible.
func (s *Service) SetEntry(ctx context.Context, subject authz.Subject, id, entryID int64, in bool) error {
	if in {
		if _, err := s.entries.Visible(ctx, subject, entryID); err != nil {
			if errors.Is(err, entries.ErrNotFound) {
				return ErrNotFound
			}
			return err
		}
	}
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		current, err := visible(ctx, q, subject, id)
		if err != nil {
			return err
		}
		if !authz.CanOn(subject, authz.EditCollection, current.OwnerID) {
			return ErrForbidden
		}
		now := s.now().Unix()
		var changed int64
		if in {
			held, err := q.CountCollectionEntries(ctx, id)
			if err != nil {
				return fmt.Errorf("count collection entries: %w", err)
			}
			if changed, err = q.AddCollectionEntry(ctx, store.AddCollectionEntryParams{CollectionID: id, EntryID: entryID, Now: now}); err != nil {
				return fmt.Errorf("add to collection: %w", err)
			}
			if changed > 0 && held >= MaxEntries {
				return ErrFull // rolls the insert back
			}
		} else if changed, err = q.RemoveCollectionEntry(ctx, store.RemoveCollectionEntryParams{CollectionID: id, EntryID: entryID}); err != nil {
			return fmt.Errorf("remove from collection: %w", err)
		}
		if changed == 0 {
			return nil
		}
		// The collection changed last comes first in the owner's list.
		if err := q.TouchCollection(ctx, store.TouchCollectionParams{Now: now, ID: id}); err != nil {
			return fmt.Errorf("touch collection: %w", err)
		}
		return nil
	})
}

// Holding returns which of the subject's collections hold an entry.
func (s *Service) Holding(ctx context.Context, subject authz.Subject, entryID int64) (map[int64]bool, error) {
	holding := map[int64]bool{}
	if !subject.SignedIn() {
		return holding, nil
	}
	ids, err := s.q.ListCollectionIDsHolding(ctx, store.ListCollectionIDsHoldingParams{OwnerID: subject.UserID, EntryID: entryID})
	if err != nil {
		return nil, fmt.Errorf("list collections of entry: %w", err)
	}
	for _, id := range ids {
		holding[id] = true
	}
	return holding, nil
}

// nameTaken turns the violation of "one name per owner" into a message
// for the form.
func nameTaken(err error, what string) error {
	if err == nil {
		return nil
	}
	if db.IsUniqueViolation(err) {
		return validation.Errors{NameField: "You already have a collection with this name."}
	}
	return fmt.Errorf("%s: %w", what, err)
}

// clean normalises what was typed and says what is wrong with it.
func clean(in Input) (Input, validation.Errors) {
	errs := validation.Errors{}
	in.Name = strings.Join(strings.Fields(strings.Map(dropControl(false), in.Name)), " ")
	switch {
	case in.Name == "":
		errs.Add(NameField, "Give the collection a name.")
	case utf8.RuneCountInString(in.Name) > NameMaxLen:
		errs.Add(NameField, fmt.Sprintf("Keep the name to %d characters.", NameMaxLen))
	}
	in.Description = strings.ReplaceAll(in.Description, "\r\n", "\n")
	in.Description = strings.TrimSpace(strings.Map(dropControl(true), strings.ReplaceAll(in.Description, "\r", "\n")))
	if utf8.RuneCountInString(in.Description) > DescriptionMaxLen {
		errs.Add(DescriptionField, fmt.Sprintf("Keep the description to %d characters.", DescriptionMaxLen))
	}
	return in, errs
}

// dropControl maps control characters to a space; line breaks stay when
// the text may have several lines.
func dropControl(multiline bool) func(rune) rune {
	return func(r rune) rune {
		if unicode.IsControl(r) && !(multiline && r == '\n') {
			return ' '
		}
		return r
	}
}
