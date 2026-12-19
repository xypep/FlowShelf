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

// ErrNotPublished means that a draft was to be verified, or an entry a
// moderator has hidden: there is nothing that others could rely on.
var ErrNotPublished = errors.New("only published entries can be verified")

// Verifier is who set the verified mark of an entry.
type Verifier struct {
	Name     string
	RoleName string
}

// SetVerified sets the verified mark of an entry, or removes it. Only
// whoever moderates may; setting it again keeps the first verifier.
func (s *Service) SetVerified(ctx context.Context, subject authz.Subject, id int64, on bool) error {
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
		if !authz.Can(subject, authz.VerifyEntry) {
			return ErrForbidden
		}
		params := store.SetEntryVerifiedParams{ID: id}
		if on {
			if entry.Status != store.EntryPublished || entry.HiddenAt != nil {
				return ErrNotPublished
			}
			if entry.VerifiedAt != nil {
				return nil
			}
			now := s.now().Unix()
			params.VerifiedAt, params.VerifiedBy = &now, &subject.UserID
		}
		if err := q.SetEntryVerified(ctx, params); err != nil {
			return fmt.Errorf("set verified mark: %w", err)
		}
		return nil
	})
}

// contents is the set of file contents an entry offers for download.
type contents map[string]bool

func contentsOf(ctx context.Context, q *store.Queries, entryID int64) (contents, error) {
	hashes, err := q.ListEntryContentHashes(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry contents: %w", err)
	}
	set := make(contents, len(hashes))
	for _, hash := range hashes {
		set[hash] = true
	}
	// A text (a blueprint) is content the mark vouches for as well.
	texts, err := q.ListEntryTextHashes(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry texts: %w", err)
	}
	for _, hash := range texts {
		set["text:"+hash] = true
	}
	return set, nil
}

// dropStaleMark removes the verified mark when a change takes away what
// it vouches for: the entry became a draft again, or it offers a file
// content it did not offer when the moderator looked at it. Changes to
// the files by someone who may verify keep the mark; so do changes to the
// text and taking files away.
func dropStaleMark(ctx context.Context, q *store.Queries, subject authz.Subject, entry store.Entry, before contents, draft bool) error {
	if entry.VerifiedAt == nil {
		return nil
	}
	if draft {
		return clearMark(ctx, q, entry.ID)
	}
	if authz.Can(subject, authz.VerifyEntry) {
		return nil
	}
	after, err := contentsOf(ctx, q, entry.ID)
	if err != nil {
		return err
	}
	for hash := range after {
		if !before[hash] {
			return clearMark(ctx, q, entry.ID)
		}
	}
	return nil
}

func clearMark(ctx context.Context, q *store.Queries, entryID int64) error {
	if err := q.SetEntryVerified(ctx, store.SetEntryVerifiedParams{ID: entryID}); err != nil {
		return fmt.Errorf("remove verified mark: %w", err)
	}
	return nil
}

// verifierOf loads who verified an entry; nil when it is not verified or
// the account is gone.
func verifierOf(ctx context.Context, q *store.Queries, entry store.Entry) (*Verifier, error) {
	if entry.VerifiedAt == nil || entry.VerifiedBy == nil {
		return nil, nil
	}
	user, err := q.GetUser(ctx, *entry.VerifiedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load verifier: %w", err)
	}
	role, err := q.GetRole(ctx, user.Role)
	if err != nil {
		return nil, fmt.Errorf("load role of verifier: %w", err)
	}
	return &Verifier{Name: user.Username, RoleName: role.Name}, nil
}
