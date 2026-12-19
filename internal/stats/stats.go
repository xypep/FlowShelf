// Package stats adds up what the instance holds and how it is used: the
// numbers of the statistics page.
package stats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
)

// ErrForbidden means the subject may not see instance-wide statistics.
var ErrForbidden = errors.New("statistics are not available to this account")

// Ranges are the periods on offer, in days; DefaultRange is shown first.
var Ranges = []int{7, 14, 90}

// DefaultRange is the period of the page as it opens.
const DefaultRange = 14

// topEntries is how many entries the "top" list holds.
const topEntries = 5

// dayLayout is how the statistics tables name a day (UTC).
const dayLayout = "2006-01-02"

// ValidRange returns days if it is on offer, otherwise the default.
func ValidRange(days int) int {
	for _, r := range Ranges {
		if r == days {
			return days
		}
	}
	return DefaultRange
}

// Day is the use of the instance on one day (UTC). Favorites are those
// added on the day and still kept: taking a favorite back removes it.
type Day struct {
	Date      time.Time
	Views     int64
	Downloads int64
	Favorites int64
}

// CategoryStorage is the size of the files filed in a top-level category
// and everything below it.
type CategoryStorage struct {
	Name  string
	Bytes int64
}

// TopEntry is one of the most viewed entries of the period, with what
// happened to it in the period.
type TopEntry struct {
	ID        int64
	Title     string
	Category  *categories.Node
	Views     int64
	Downloads int64
	Favorites int64
}

// Overview is everything the statistics page shows.
type Overview struct {
	// Days is the length of the period; it ends today.
	Days int
	// Entries counts what is published; NewEntries those published in
	// the period.
	Entries    int
	NewEntries int
	// Views and Downloads are the sums of the period.
	Views     int64
	Downloads int64
	// Favorites counts what members keep as a favorite right now;
	// NewFavorites those added in the period.
	Favorites    int64
	NewFavorites int64
	// PerDay has one item per day of the period, oldest first, days
	// without use included.
	PerDay []Day
	// StoredFiles and StoredBytes say what the disk holds; identical
	// content counts once.
	StoredFiles int64
	StoredBytes int64
	// Storage lists the top-level categories that hold files, largest
	// first. Sizes are those of the files as uploaded.
	Storage []CategoryStorage
	Top     []TopEntry
}

// Service reads the statistics.
type Service struct {
	db  *sql.DB
	q   *store.Queries
	now func() time.Time
}

// NewService creates a Service.
func NewService(conn *sql.DB) *Service {
	return &Service{db: conn, q: store.New(conn), now: time.Now}
}

// Overview adds up the instance for the last days (see ValidRange). Only
// subjects with authz.ViewInstanceStat get an answer: the numbers cover
// every entry, drafts and private ones included.
func (s *Service) Overview(ctx context.Context, subject authz.Subject, days int) (Overview, error) {
	if !authz.Can(subject, authz.ViewInstanceStat) {
		return Overview{}, ErrForbidden
	}
	days = ValidRange(days)
	today := s.now().UTC().Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, -(days - 1))
	out := Overview{Days: days}

	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(published_at >= ?), 0)
		FROM entries WHERE status = 'published'`, first.Unix()).Scan(&out.Entries, &out.NewEntries); err != nil {
		return Overview{}, fmt.Errorf("count entries: %w", err)
	}
	var err error
	if out.PerDay, err = s.perDay(ctx, first, days); err != nil {
		return Overview{}, err
	}
	for _, day := range out.PerDay {
		out.Views += day.Views
		out.Downloads += day.Downloads
		out.NewFavorites += day.Favorites
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM favorites`).Scan(&out.Favorites); err != nil {
		return Overview{}, fmt.Errorf("count favorites: %w", err)
	}
	totals, err := s.q.BlobTotals(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("sum up stored content: %w", err)
	}
	out.StoredFiles, out.StoredBytes = totals.Blobs, totals.Bytes

	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return Overview{}, err
	}
	if out.Storage, err = s.storage(ctx, tree); err != nil {
		return Overview{}, err
	}
	if out.Top, err = s.top(ctx, tree, first); err != nil {
		return Overview{}, err
	}
	return out, nil
}

// perDay reads the days of the period and fills the ones nobody came.
func (s *Service) perDay(ctx context.Context, first time.Time, days int) ([]Day, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT day, COALESCE(SUM(views), 0), COALESCE(SUM(downloads), 0)
		FROM entry_daily_stats WHERE day >= ? GROUP BY day`, first.Format(dayLayout))
	if err != nil {
		return nil, fmt.Errorf("read daily statistics: %w", err)
	}
	defer rows.Close()
	byDay := map[string]Day{}
	for rows.Next() {
		var name string
		var day Day
		if err := rows.Scan(&name, &day.Views, &day.Downloads); err != nil {
			return nil, fmt.Errorf("read daily statistics: %w", err)
		}
		byDay[name] = day
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read daily statistics: %w", err)
	}
	favorites, err := s.favoritesPerDay(ctx, first)
	if err != nil {
		return nil, err
	}
	out := make([]Day, days)
	for i := range out {
		date := first.AddDate(0, 0, i)
		name := date.Format(dayLayout)
		out[i] = byDay[name]
		out[i].Date = date
		out[i].Favorites = favorites[name]
	}
	return out, nil
}

// favoritesPerDay counts the favorites added since first by the day (UTC)
// they were added.
func (s *Service) favoritesPerDay(ctx context.Context, first time.Time) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT strftime('%Y-%m-%d', created_at, 'unixepoch'), COUNT(*)
		FROM favorites WHERE created_at >= ? GROUP BY 1`, first.Unix())
	if err != nil {
		return nil, fmt.Errorf("read favorites by day: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var day string
		var n int64
		if err := rows.Scan(&day, &n); err != nil {
			return nil, fmt.Errorf("read favorites by day: %w", err)
		}
		out[day] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read favorites by day: %w", err)
	}
	return out, nil
}

// storage sums the files and pictures of the entries per top-level
// category.
func (s *Service) storage(ctx context.Context, tree *categories.Tree) ([]CategoryStorage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT category_id, SUM(bytes) FROM (
			SELECT e.category_id AS category_id, f.size AS bytes FROM entry_files f JOIN entries e ON e.id = f.entry_id
			UNION ALL
			SELECT e.category_id, i.size FROM entry_images i JOIN entries e ON e.id = i.entry_id
		) GROUP BY category_id`)
	if err != nil {
		return nil, fmt.Errorf("sum up files by category: %w", err)
	}
	defer rows.Close()
	byRoot := map[*categories.Node]int64{}
	for rows.Next() {
		var id, bytes int64
		if err := rows.Scan(&id, &bytes); err != nil {
			return nil, fmt.Errorf("sum up files by category: %w", err)
		}
		node := tree.ByID(id)
		if node == nil {
			continue
		}
		if up := node.Ancestors(); len(up) > 0 {
			node = up[0]
		}
		byRoot[node] += bytes
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sum up files by category: %w", err)
	}
	out := make([]CategoryStorage, 0, len(byRoot))
	for node, bytes := range byRoot {
		if bytes > 0 {
			out = append(out, CategoryStorage{Name: node.Name, Bytes: bytes})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// top lists the entries with the most views since first; downloads break
// ties. Entries nobody opened or downloaded in the period stay out.
func (s *Service) top(ctx context.Context, tree *categories.Tree, first time.Time) ([]TopEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.title, e.category_id, SUM(s.views) AS v, SUM(s.downloads) AS d,
		       (SELECT COUNT(*) FROM favorites f WHERE f.entry_id = e.id AND f.created_at >= ?)
		FROM entry_daily_stats s JOIN entries e ON e.id = s.entry_id
		WHERE s.day >= ?
		GROUP BY e.id HAVING v + d > 0
		ORDER BY v DESC, d DESC, e.id
		LIMIT ?`, first.Unix(), first.Format(dayLayout), topEntries)
	if err != nil {
		return nil, fmt.Errorf("rank entries: %w", err)
	}
	defer rows.Close()
	var out []TopEntry
	for rows.Next() {
		var entry TopEntry
		var categoryID int64
		if err := rows.Scan(&entry.ID, &entry.Title, &categoryID, &entry.Views, &entry.Downloads, &entry.Favorites); err != nil {
			return nil, fmt.Errorf("rank entries: %w", err)
		}
		entry.Category = tree.ByID(categoryID)
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rank entries: %w", err)
	}
	return out, nil
}
