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
	// VerifiedOnly keeps the entries a moderator has confirmed.
	VerifiedOnly bool
	// Tags keeps the entries that carry every one of these tags
	// (normalised names).
	Tags []string
	// State keeps one shelf: public, unlisted, private or drafts. It only
	// narrows what the subject gets listed anyway.
	State State
	// Favorites keeps the entries the subject marked as favourites, the
	// one marked last first.
	Favorites bool
	// CollectionID keeps the entries of one collection, the one added
	// last first. Whether the subject may see the collection itself is
	// the caller's question (package collections); which of its entries
	// they get listed is decided here like for every listing.
	CollectionID int64
	// SimilarTo keeps what resembles this entry – filed in its category
	// or below, or sharing a tag with it – and puts the closest first;
	// the entry itself is left out. Sort is ignored then.
	SimilarTo *Entry
	// Sort is the order; see the Sort constants.
	Sort Sort
	// Page starts at 1.
	Page    int
	PerPage int
}

// Sort is the order of a listing.
type Sort string

const (
	// SortDefault puts the latest change first; a search puts the best
	// hits first.
	SortDefault Sort = ""
	// SortPopular ranks like the home page: views plus weighted downloads,
	// with a bonus for verified entries.
	SortPopular Sort = "popular"
	// SortNewest puts what was published last first.
	SortNewest Sort = "newest"
	// SortDownloads puts the most downloaded entries first.
	SortDownloads Sort = "downloads"
)

// newestFirst orders by publication; a draft counts from its last change.
const newestFirst = "COALESCE(e.published_at, e.updated_at) DESC, e.id DESC"

// orderSQL returns the ORDER BY of a sort. Only fixed SQL comes out of it.
func (s Sort) orderSQL() string {
	switch s {
	case SortPopular:
		return popularScore + " DESC, e.verified_at IS NULL, " + newestFirst
	case SortNewest:
		return newestFirst
	case SortDownloads:
		return "e.downloads DESC, " + newestFirst
	}
	return "e.updated_at DESC, e.id DESC"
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
	Views      int64
	Downloads  int64
	Verified   bool
	// Hidden is set while a moderator has taken the entry out of sight;
	// only its owner and moderators find it in a listing then.
	Hidden bool
	// Cover is nil for an entry without pictures.
	Cover *Cover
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

	root, ok := resolve(tree, opts.Category)
	if !ok {
		return listing, nil
	}
	pick, err := s.pickOf(ctx, subject, opts)
	if err != nil {
		return Listing{}, err
	}
	if pick.empty {
		return listing, nil
	}
	condition, args := pick.scope.ListedSQL("e", idsWithin(tree, subject, root))
	if opts.OwnerID != 0 {
		condition += " AND e.owner_id = ?"
		args = append(args, opts.OwnerID)
	}
	if opts.VerifiedOnly {
		condition += " AND e.verified_at IS NOT NULL"
	}
	condition += opts.State.conditionSQL("e")
	for _, tag := range opts.Tags {
		condition += " AND EXISTS (SELECT 1 FROM entry_tags et JOIN tags t ON t.id = et.tag_id WHERE et.entry_id = e.id AND t.name = ?)"
		args = append(args, tag)
	}
	// Filter.Where already starts each of its conditions with " AND".
	filterSQL, filterArgs := opts.Filter.Where("e.id")
	condition += filterSQL
	args = append(args, filterArgs...)

	// A search joins the full-text index; everything else stays the same,
	// so a hit is never shown to someone the plain listing would not show it to.
	from, snippet, order := "entries e"+pick.join, "''", opts.Sort.orderSQL()
	if pick.order != "" && opts.Sort == SortDefault {
		order = pick.order
	}
	if search.Normalize(opts.Query) != "" {
		match := search.Match(opts.Query)
		if match == "" {
			return listing, nil // nothing searchable was typed
		}
		from += " JOIN " + search.Table + " ON " + search.Table + ".rowid = e.id"
		condition = search.Table + " MATCH ? AND " + condition
		args = append([]any{match}, args...)
		snippet = search.Snippet
		if opts.Sort == SortDefault {
			order = search.Relevance + ", " + order
		}
	}

	var orderArgs []any
	if like := opts.SimilarTo; like != nil {
		// Without a category nothing is "the same": only tags count.
		var near []int64
		if like.Category != nil {
			near = idsWithin(tree, subject, like.Category)
		}
		likeSQL, likeArgs, rank, rankArgs := similarSQL(like.ID, near)
		condition += likeSQL
		args = append(args, likeArgs...)
		order, orderArgs = rank, rankArgs
	}

	// The placeholders of the joins come before those of the conditions.
	args = append(pick.args, args...)

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+from+" WHERE "+condition, args...).Scan(&listing.Total); err != nil {
		return Listing{}, fmt.Errorf("count entries: %w", err)
	}
	// A page past the end shows the last page instead of nothing.
	listing.Page = min(listing.Page, listing.Pages())

	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.title, e.description, e.category_id, e.owner_id, u.username,
		       e.visibility, e.status, e.updated_at, e.views, e.downloads, e.verified_at IS NOT NULL,
		       e.hidden_at IS NOT NULL, COALESCE(i.id, 0), COALESCE(i.width, 0), COALESCE(i.height, 0), `+snippet+`
		FROM `+from+` JOIN users u ON u.id = e.owner_id
		LEFT JOIN `+coverJoin+`
		WHERE `+condition+`
		ORDER BY `+order+`
		LIMIT ? OFFSET ?`,
		append(append(args, orderArgs...), listing.PerPage, (listing.Page-1)*listing.PerPage)...)
	if err != nil {
		return Listing{}, fmt.Errorf("list entries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item Summary
		var description, snippet string
		var categoryID int64
		cover := Cover{}
		if err := rows.Scan(&item.ID, &item.Title, &description, &categoryID, &item.OwnerID, &item.OwnerName,
			&item.Visibility, &item.Status, &item.UpdatedAt, &item.Views, &item.Downloads, &item.Verified,
			&item.Hidden, &cover.ImageID, &cover.Width, &cover.Height, &snippet); err != nil {
			return Listing{}, fmt.Errorf("read entry row: %w", err)
		}
		if cover.ImageID != 0 {
			cover.EntryID = item.ID
			item.Cover = &cover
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
