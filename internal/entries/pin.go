package entries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
)

// ErrNotPublic means that an entry was to be pinned that the home page
// does not show: a draft, one that is private or unlisted, or one a
// moderator has hidden.
var ErrNotPublic = errors.New("only published, public entries can be pinned")

// SetPinned puts an entry on top of the featured entries of the home
// page, or takes it down again. Only admins may. The latest pin leads;
// pinning what is pinned already keeps its place.
func (s *Service) SetPinned(ctx context.Context, subject authz.Subject, id int64, on bool) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		tree, err := categories.LoadTree(ctx, q)
		if err != nil {
			return err
		}
		entry, err := visible(ctx, q, tree, subject, id)
		if err != nil {
			return err
		}
		if !authz.Can(subject, authz.PinEntry) {
			return ErrForbidden
		}
		params := store.SetEntryPinnedParams{ID: id}
		if on {
			if !featurable(entry.Status, entry.Visibility) || entry.HiddenAt != nil {
				return ErrNotPublic
			}
			if entry.PinnedAt != nil {
				return nil
			}
			now := s.now().Unix()
			params.PinnedAt = &now
		}
		if err := q.SetEntryPinned(ctx, params); err != nil {
			return fmt.Errorf("set pin: %w", err)
		}
		return nil
	})
}

// featurable reports whether the home page can put an entry forward.
func featurable(status store.EntryStatus, visibility store.EntryVisibility) bool {
	return status == store.EntryPublished && visibility == store.EntryPublic
}

// dropLostPin takes the pin away from an entry a change hid from the
// home page. A pin that shows nothing would come back by surprise when
// the entry is made public again much later.
func dropLostPin(ctx context.Context, q *store.Queries, entry store.Entry, stillShown bool) error {
	if entry.PinnedAt == nil || stillShown {
		return nil
	}
	if err := q.SetEntryPinned(ctx, store.SetEntryPinnedParams{ID: entry.ID}); err != nil {
		return fmt.Errorf("remove pin: %w", err)
	}
	return nil
}
