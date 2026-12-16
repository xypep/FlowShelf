package entries

import (
	"context"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/markdown"
	"github.com/xypep/flowshelf/internal/search"
	"github.com/xypep/flowshelf/internal/store"
)

// Paging defaults.
const (
	DefaultPerPage = 24
	MaxPerPage     = 100
	excerptLength  = 160
)

// ListOptions narrows a listing.
type ListOptions struct {
	// Category limits the listing to a category and everything below it.
	Category *categories.Node
	// OwnerID limits the listing to one member's entries.
	OwnerID int64
	// Filter holds conditions on the category's fields.
	Filter fields.Filter
	// Query is a full-text search as typed (title, description, tags,
	// author). With a query the best hits come first.
	Query string
	// Page starts at 1.
	Page    int
	PerPage int
}

// Summary is one row of a listing.
type Summary struct {
	ID      int64
	Title   string
	Excerpt string
	// Snippet is the part of the description around the search hits; it
	// is only set when the listing was searched.
	Snippet    []search.Segment
	Category   *categories.Node
	OwnerID    int64
	OwnerName  string
	Visibility store.EntryVisibility
	Status     store.EntryStatus
	UpdatedAt  int64
}

// Listing is one page of entries.
type Listing struct {
	Items   []Summary
	Total   int
	Page    int
	PerPage int
}

// Pages is the number of pages, at least 1.
func (l Listing) Pages() int {
	if l.Total == 0 {
		return 1
	}
	return (l.Total + l.PerPage - 1) / l.PerPage
}

// List returns the entries the subject may come across, newest change
// first; a search puts the best hits first. Which entries those are is
// decided by authz.EntryScope alone, searched or not.
func (s *Service) List(ctx context.Context, subject authz.Subject, opts ListOptions) (Listing, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return Listing{}, err
	}
	listing := Listing{Page: max(opts.Page, 1), PerPage: opts.PerPage}
	if listing.PerPage <= 0 {
		listing.PerPage = DefaultPerPage
	}
	listing.PerPage = min(listing.PerPage, MaxPerPage)

	// The caller's node may stem from an older snapshot of the tree, so the
	// category is looked up again by ID.
	var root *categories.Node
	if opts.Category != nil {
		if root = tree.ByID(opts.Category.ID); root == nil {
			return listing, nil
		}
	}
	var categoryIDs []int64
	for _, id := range tree.VisibleIDs(subject) {
		if root == nil || tree.ByID(id).IsWithin(root) {
			categoryIDs = append(categoryIDs, id)
		}
	}
	condition, args := authz.EntryScopeOf(subject).ListedSQL("e", categoryIDs)
	if opts.OwnerID != 0 {
		condition += " AND e.owner_id = ?"
		args = append(args, opts.OwnerID)
	}
	// Filter.Where already starts each of its conditions with " AND".
	filterSQL, filterArgs := opts.Filter.Where("e.id")
	condition += filterSQL
	args = append(args, filterArgs...)

	// A search joins the full-text index; everything else stays the same,
	// so a hit is never shown to someone the plain listing would not show it to.
	from, snippet, order := "entries e", "''", "e.updated_at DESC, e.id DESC"
	if search.Normalize(opts.Query) != "" {
		match := search.Match(opts.Query)
		if match == "" {
			return listing, nil // nothing searchable was typed
		}
		from += " JOIN " + search.Table + " ON " + search.Table + ".rowid = e.id"
		condition = search.Table + " MATCH ? AND " + condition
		args = append([]any{match}, args...)
		snippet, order = search.Snippet, search.Relevance+", "+order
	}

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+from+" WHERE "+condition, args...).Scan(&listing.Total); err != nil {
		return Listing{}, fmt.Errorf("count entries: %w", err)
	}
	// A page past the end shows the last page instead of nothing.
	listing.Page = min(listing.Page, listing.Pages())

	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.title, e.description, e.category_id, e.owner_id, u.username,
		       e.visibility, e.status, e.updated_at, `+snippet+`
		FROM `+from+` JOIN users u ON u.id = e.owner_id
		WHERE `+condition+`
		ORDER BY `+order+`
		LIMIT ? OFFSET ?`,
		append(args, listing.PerPage, (listing.Page-1)*listing.PerPage)...)
	if err != nil {
		return Listing{}, fmt.Errorf("list entries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item Summary
		var description, snippet string
		var categoryID int64
		if err := rows.Scan(&item.ID, &item.Title, &description, &categoryID, &item.OwnerID, &item.OwnerName,
			&item.Visibility, &item.Status, &item.UpdatedAt, &snippet); err != nil {
			return Listing{}, fmt.Errorf("read entry row: %w", err)
		}
		item.Category = tree.ByID(categoryID)
		item.Excerpt = markdown.Excerpt(description, excerptLength)
		item.Snippet = search.Segments(snippet)
		listing.Items = append(listing.Items, item)
	}
	if err := rows.Err(); err != nil {
		return Listing{}, fmt.Errorf("list entries: %w", err)
	}
	return listing, nil
}
