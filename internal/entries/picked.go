package entries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
)

// pick describes a listing that is limited to the entries someone picked:
// the favourites of the subject, or the entries of a collection.
type pick struct {
	// scope is the listing rule that applies: that of a personal list for
	// the subject's own picks, the general one otherwise.
	scope authz.EntryScope
	// join is added to the FROM clause, with args for its placeholders.
	join string
	args []any
	// order puts what was picked last first; "" without a pick.
	order string
	// empty means that nothing can match (no account, no such collection).
	empty bool
}

// pickOf reads the pick out of the options of a listing.
func (s *Service) pickOf(ctx context.Context, subject authz.Subject, opts ListOptions) (pick, error) {
	p := pick{scope: authz.EntryScopeOf(subject)}
	switch {
	case opts.Favorites:
		if !subject.SignedIn() {
			return pick{empty: true}, nil
		}
		p.scope = authz.Personal(subject)
		p.join = " JOIN favorites picked ON picked.entry_id = e.id AND picked.user_id = ?"
		p.args = []any{subject.UserID}
		p.order = "picked.created_at DESC, e.id DESC"
	case opts.CollectionID != 0:
		own, err := s.ownsCollection(ctx, subject, opts.CollectionID)
		if errors.Is(err, sql.ErrNoRows) {
			return pick{empty: true}, nil
		}
		if err != nil {
			return pick{}, err
		}
		if own {
			p.scope = authz.Personal(subject)
		}
		p.join = " JOIN collection_entries picked ON picked.entry_id = e.id AND picked.collection_id = ?"
		p.args = []any{opts.CollectionID}
		p.order = "picked.added_at DESC, e.id DESC"
	}
	return p, nil
}

// ownsCollection reports whether a collection is the subject's own.
func (s *Service) ownsCollection(ctx context.Context, subject authz.Subject, id int64) (bool, error) {
	var ownerID int64
	if err := s.db.QueryRowContext(ctx, "SELECT owner_id FROM collections WHERE id = ?", id).Scan(&ownerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		return false, fmt.Errorf("load collection owner: %w", err)
	}
	return subject.SignedIn() && subject.UserID == ownerID, nil
}

// CollectionSizes counts, for collections of one member, the entries the
// subject gets listed in each. For the owner that is everything they can
// still open; for everybody else only what is listed for them anyway, so
// a number never tells of an entry they may not see.
func (s *Service) CollectionSizes(ctx context.Context, subject authz.Subject, ownerID int64, ids []int64) (map[int64]int, error) {
	sizes := make(map[int64]int, len(ids))
	if len(ids) == 0 {
		return sizes, nil
	}
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return nil, err
	}
	scope := authz.EntryScopeOf(subject)
	if subject.SignedIn() && subject.UserID == ownerID {
		scope = authz.Personal(subject)
	}
	condition, conditionArgs := scope.ListedSQL("e", idsWithin(tree, subject, nil))
	args := make([]any, 0, len(ids)+1+len(conditionArgs))
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, ownerID)
	args = append(args, conditionArgs...)
	rows, err := s.db.QueryContext(ctx, `
		SELECT picked.collection_id, COUNT(*)
		FROM collection_entries picked
		JOIN collections c ON c.id = picked.collection_id
		JOIN entries e ON e.id = picked.entry_id
		WHERE picked.collection_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) AND c.owner_id = ? AND `+condition+`
		GROUP BY picked.collection_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("count collection entries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("read collection size: %w", err)
		}
		sizes[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count collection entries: %w", err)
	}
	return sizes, nil
}
