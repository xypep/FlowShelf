// Package favorites keeps the entries members mark for themselves.
//
// A member's list is theirs alone. What others see is the number of
// members who marked an entry.
package favorites

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/store"
)

// Errors returned by the service. An entry the subject may not see is
// reported as ErrNotFound, like the entry itself.
var (
	ErrNotFound  = errors.New("entry not found")
	ErrForbidden = errors.New("not allowed to keep favourites")
)

// Service reads and writes favourites.
type Service struct {
	q       *store.Queries
	entries *entries.Service
	now     func() time.Time
}

// NewService returns a Service; entries decides who sees which entry.
func NewService(conn *sql.DB, entries *entries.Service) *Service {
	return &Service{q: store.New(conn), entries: entries, now: time.Now}
}

// Set marks an entry as a favourite of the subject, or takes the mark
// away. Doing either twice changes nothing.
func (s *Service) Set(ctx context.Context, subject authz.Subject, entryID int64, on bool) error {
	if !authz.Can(subject, authz.Favorite) {
		return ErrForbidden
	}
	if !on {
		// Always possible, also for an entry that was hidden since.
		if err := s.q.RemoveFavorite(ctx, store.RemoveFavoriteParams{UserID: subject.UserID, EntryID: entryID}); err != nil {
			return fmt.Errorf("remove favourite: %w", err)
		}
		return nil
	}
	if _, err := s.entries.Visible(ctx, subject, entryID); err != nil {
		if errors.Is(err, entries.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	if err := s.q.AddFavorite(ctx, store.AddFavoriteParams{UserID: subject.UserID, EntryID: entryID, Now: s.now().Unix()}); err != nil {
		return fmt.Errorf("add favourite: %w", err)
	}
	return nil
}

// Has reports whether the subject marked the entry. A visitor without an
// account has no favourites.
func (s *Service) Has(ctx context.Context, subject authz.Subject, entryID int64) (bool, error) {
	if !subject.SignedIn() {
		return false, nil
	}
	found, err := s.q.IsFavorite(ctx, store.IsFavoriteParams{UserID: subject.UserID, EntryID: entryID})
	if err != nil {
		return false, fmt.Errorf("look up favourite: %w", err)
	}
	return found != 0, nil
}

// Count is the number of members who marked an entry. It belongs to the
// entry: show it only to someone who may see that.
func (s *Service) Count(ctx context.Context, entryID int64) (int64, error) {
	n, err := s.q.CountFavorites(ctx, entryID)
	if err != nil {
		return 0, fmt.Errorf("count favourites: %w", err)
	}
	return n, nil
}
