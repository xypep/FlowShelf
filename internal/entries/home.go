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

// FeaturedOrder is how the featured entries are ranked.
type FeaturedOrder string

const (
	// Popular ranks by everything an entry has collected so far.
	Popular FeaturedOrder = "popular"
	// Trending ranks by what an entry collected lately: the older a day,
	// the less it counts.
	Trending FeaturedOrder = "trending"
)

// How the ranking weighs things. A download says more than a look at the
// page, and an entry a moderator has confirmed gets a head start.
//
// For Trending a day counts half as much every TrendingHalfLife days:
// today in full, three days ago half, six days ago a quarter. Days older
// than TrendingDays are left out; they would add less than a twentieth.
const (
	TrendingHalfLife = 3
	TrendingDays     = 14
	downloadWeight   = "3"
	verifiedBonus    = "1.5"
)

// Cover is the first picture of an entry.
type Cover struct {
	EntryID int64
	ImageID int64
	Width   int
	Height  int
}

// Card is an entry as cards show it.
type Card struct {
	ID        int64
	Title     string
	Category  *categories.Node
	OwnerName string
	Views     int64
	Downloads int64
	Verified  bool
	Pinned    bool
	// Cover is nil for an entry without pictures.
	Cover *Cover
}

// coverJoin attaches the cover picture (if any) of entry e as i.
const coverJoin = `entry_images i ON i.id = (
	SELECT c.id FROM entry_images c WHERE c.entry_id = e.id ORDER BY c.position, c.id LIMIT 1)`

// The ranking as SQL over entries e: what an entry has collected so far,
// times the head start of a verified entry.
const (
	verifiedFactor = "CASE WHEN e.verified_at IS NULL THEN 1.0 ELSE " + verifiedBonus + " END"
	popularScore   = "(e.views + " + downloadWeight + " * e.downloads) * " + verifiedFactor
)

// resolve looks a caller's node up in this snapshot of the tree: the node
// may stem from another one. ok is false when the category is gone.
func resolve(tree *categories.Tree, node *categories.Node) (root *categories.Node, ok bool) {
	if node == nil {
		return nil, true
	}
	root = tree.ByID(node.ID)
	return root, root != nil
}

// idsWithin returns the categories below root (root included) the subject
// may see; with a nil root, all of them.
func idsWithin(tree *categories.Tree, subject authz.Subject, root *categories.Node) []int64 {
	root, ok := resolve(tree, root)
	if !ok {
		return nil
	}
	var ids []int64
	for _, id := range tree.VisibleIDs(subject) {
		if root == nil || tree.ByID(id).IsWithin(root) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Featured returns the entries the home page puts forward, best first:
// pinned entries (latest pin first), then by the given order. Only
// published public entries in categories the subject may see take part,
// so own drafts never show up here.
//
// The score is views plus weighted downloads – of all time for Popular,
// of the last days with a decay over time for Trending – times a bonus
// for verified entries. Entries nobody has looked at yet follow, newest
// first, so a young archive shows what it has.
func (s *Service) Featured(ctx context.Context, tree *categories.Tree, subject authz.Subject, order FeaturedOrder, limit int) ([]Card, error) {
	condition, args := authz.PublicScope().ListedSQL("e", idsWithin(tree, subject, nil))
	join, score := "", popularScore
	if order == Trending {
		// Days are written as text (UTC), so they compare like dates. A
		// day in the future (a clock that was set back) counts like today.
		today := s.now().UTC()
		since := today.AddDate(0, 0, -(TrendingDays - 1)).Format(dayLayout)
		join = `LEFT JOIN (
			SELECT entry_id, SUM((views + ` + downloadWeight + ` * downloads)
			       * pow(0.5, MAX(julianday(?) - julianday(day), 0) / ?)) AS heat
			FROM entry_daily_stats WHERE day >= ? GROUP BY entry_id) t ON t.entry_id = e.id`
		args = append([]any{today.Format(dayLayout), float64(TrendingHalfLife), since}, args...)
		score = "COALESCE(t.heat, 0) * " + verifiedFactor + " DESC, " + popularScore
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.title, e.category_id, u.username, e.views, e.downloads,
		       e.verified_at IS NOT NULL, e.pinned_at IS NOT NULL,
		       COALESCE(i.id, 0), COALESCE(i.width, 0), COALESCE(i.height, 0)
		FROM entries e JOIN users u ON u.id = e.owner_id
		LEFT JOIN `+coverJoin+`
		`+join+`
		WHERE `+condition+`
		ORDER BY e.pinned_at IS NULL, e.pinned_at DESC, `+score+` DESC,
		         e.verified_at IS NULL, e.published_at DESC, e.id DESC
		LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list featured entries: %w", err)
	}
	defer rows.Close()
	var cards []Card
	for rows.Next() {
		var card Card
		var categoryID int64
		cover := Cover{}
		if err := rows.Scan(&card.ID, &card.Title, &categoryID, &card.OwnerName, &card.Views, &card.Downloads,
			&card.Verified, &card.Pinned, &cover.ImageID, &cover.Width, &cover.Height); err != nil {
			return nil, fmt.Errorf("read featured entry: %w", err)
		}
		card.Category = tree.ByID(categoryID)
		if cover.ImageID != 0 {
			cover.EntryID = card.ID
			card.Cover = &cover
		}
		cards = append(cards, card)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list featured entries: %w", err)
	}
	return cards, nil
}

// Counts tells how many entries the listing of each category holds for one
// subject (see CountByCategory).
type Counts map[int64]int

// Within is the number of entries in a category and everything below it:
// the number its category page lists.
func (c Counts) Within(node *categories.Node) int {
	total := c[node.ID]
	for _, child := range node.Children {
		total += c.Within(child)
	}
	return total
}

// CountByCategory counts the entries the subject would find listed in each
// category – the same rule as List, so the numbers match the pages they
// lead to.
func (s *Service) CountByCategory(ctx context.Context, tree *categories.Tree, subject authz.Subject) (Counts, error) {
	condition, args := authz.EntryScopeOf(subject).ListedSQL("e", idsWithin(tree, subject, nil))
	rows, err := s.db.QueryContext(ctx, "SELECT e.category_id, COUNT(*) FROM entries e WHERE "+condition+" GROUP BY e.category_id", args...)
	if err != nil {
		return nil, fmt.Errorf("count entries by category: %w", err)
	}
	defer rows.Close()
	counts := Counts{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("read entry count: %w", err)
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count entries by category: %w", err)
	}
	return counts, nil
}

// Covers returns the cover pictures of the entries changed last in a
// category and everything below it, at most limit of them. It follows the
// listing rule: a picture is shown to whoever finds its entry listed there.
func (s *Service) Covers(ctx context.Context, tree *categories.Tree, subject authz.Subject, root *categories.Node, limit int) ([]Cover, error) {
	condition, args := authz.EntryScopeOf(subject).ListedSQL("e", idsWithin(tree, subject, root))
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, i.id, i.width, i.height
		FROM entries e JOIN `+coverJoin+`
		WHERE `+condition+`
		ORDER BY e.updated_at DESC, e.id DESC
		LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list covers: %w", err)
	}
	defer rows.Close()
	var covers []Cover
	for rows.Next() {
		var cover Cover
		if err := rows.Scan(&cover.EntryID, &cover.ImageID, &cover.Width, &cover.Height); err != nil {
			return nil, fmt.Errorf("read cover: %w", err)
		}
		covers = append(covers, cover)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list covers: %w", err)
	}
	return covers, nil
}

// Random picks one of the entries listed for the subject in a category and
// everything below it. ErrNotFound means there is nothing to pick from.
func (s *Service) Random(ctx context.Context, tree *categories.Tree, subject authz.Subject, root *categories.Node) (int64, error) {
	condition, args := authz.EntryScopeOf(subject).ListedSQL("e", idsWithin(tree, subject, root))
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT e.id FROM entries e WHERE "+condition+" ORDER BY RANDOM() LIMIT 1", args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("pick a random entry: %w", err)
	}
	return id, nil
}

// CountView notes that the page of an entry was opened: on the entry and
// on the day. The caller decides which visits count.
func (s *Service) CountView(ctx context.Context, entryID int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		counted, err := q.CountEntryView(ctx, entryID)
		if err != nil {
			return fmt.Errorf("count entry view: %w", err)
		}
		if counted == 0 {
			return nil
		}
		day := s.now().UTC().Format(dayLayout)
		if err := q.CountDailyView(ctx, store.CountDailyViewParams{EntryID: entryID, Day: day}); err != nil {
			return fmt.Errorf("count view of the day: %w", err)
		}
		return nil
	})
}
