package entries

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/markdown"
	"github.com/xypep/flowshelf/internal/search"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/tags"
)

// indexEntry writes the search document of an entry from what is stored,
// inside the transaction that changed it.
func indexEntry(ctx context.Context, tx *sql.Tx, q *store.Queries, id int64) error {
	var doc search.Document
	var description, owner, originalAuthor string
	err := tx.QueryRowContext(ctx, `
		SELECT e.title, e.description, e.original_author, u.username
		FROM entries e JOIN users u ON u.id = e.owner_id
		WHERE e.id = ?`, id).Scan(&doc.Title, &description, &originalAuthor, &owner)
	if err != nil {
		return fmt.Errorf("read entry %d for the search index: %w", id, err)
	}
	doc.Description = markdown.Text(description)
	doc.Authors = []string{owner, originalAuthor}
	if doc.Tags, err = tags.OfEntry(ctx, q, id); err != nil {
		return err
	}
	return search.Index(ctx, tx, id, doc)
}

// SyncSearchIndex rebuilds the search index when it does not hold exactly
// one document per entry, for example after restoring a backup made
// before the index existed. It reports whether it had to rebuild.
func (s *Service) SyncSearchIndex(ctx context.Context) (bool, error) {
	var missing, orphaned int
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM entries WHERE id NOT IN (SELECT rowid FROM `+search.Table+`)),
		       (SELECT COUNT(*) FROM `+search.Table+` WHERE rowid NOT IN (SELECT id FROM entries))`).
		Scan(&missing, &orphaned)
	if err != nil {
		return false, fmt.Errorf("check the search index: %w", err)
	}
	if missing == 0 && orphaned == 0 {
		return false, nil
	}
	return true, s.RebuildSearchIndex(ctx)
}

// RebuildSearchIndex writes the search document of every entry anew.
func (s *Service) RebuildSearchIndex(ctx context.Context) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		if err := search.Clear(ctx, tx); err != nil {
			return err
		}
		ids, err := entryIDs(ctx, tx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := indexEntry(ctx, tx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func entryIDs(ctx context.Context, tx *sql.Tx) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM entries ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list entries for the search index: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("list entries for the search index: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
