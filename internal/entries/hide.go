package entries

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
)

// SetHidden takes an entry out of sight or restores it. Only whoever
// moderates may. A hidden entry is seen by its owner and by moderators
// alone, whatever its visibility says; the owner can still change and
// delete it, but not bring it back.
//
// Hiding takes the pin and the verified mark away: both put an entry
// forward, and neither should return unseen when it is restored. Hiding
// what is hidden keeps the time it was hidden at.
func (s *Service) SetHidden(ctx context.Context, subject authz.Subject, id int64, on bool) error {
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
		if !authz.Can(subject, authz.ModerateContent) {
			return ErrForbidden
		}
		params := store.SetEntryHiddenParams{ID: id}
		if on {
			if entry.HiddenAt != nil {
				return nil
			}
			now := s.now().Unix()
			params.HiddenAt = &now
			if err := q.ClearEntryMarks(ctx, id); err != nil {
				return fmt.Errorf("remove marks of hidden entry: %w", err)
			}
		}
		if err := q.SetEntryHidden(ctx, params); err != nil {
			return fmt.Errorf("set hidden: %w", err)
		}
		return nil
	})
}
