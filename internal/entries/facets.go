package entries

import (
	"context"
	"fmt"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
)

// TagCount is a tag and the number of entries that carry it.
type TagCount struct {
	Name    string
	Entries int
}

// Facets tell what a category holds, for the filter next to its listing.
type Facets struct {
	// Options counts the entries per option of select and multiselect
	// fields (key: option ID). Options nobody chose are missing.
	Options map[int64]int
	// Tags are the most used tags, most used first.
	Tags []TagCount
	// Verified counts the entries a moderator has confirmed.
	Verified int
}

// Facets counts over everything the subject's listing of the category (and
// what is below it) holds; a nil root means the whole archive. The counts
// follow the same rule as List without filters, so a number never hints at
// an entry the listing would not show. At most tagLimit tags are returned.
func (s *Service) Facets(ctx context.Context, tree *categories.Tree, subject authz.Subject, root *categories.Node, tagLimit int) (Facets, error) {
	facets := Facets{Options: map[int64]int{}}
	listed, args := authz.EntryScopeOf(subject).ListedSQL("e", idsWithin(tree, subject, root))

	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM entries e WHERE e.verified_at IS NOT NULL AND "+listed, args...).Scan(&facets.Verified); err != nil {
		return Facets{}, fmt.Errorf("count verified entries: %w", err)
	}

	options, err := s.db.QueryContext(ctx, `
		SELECT v.option_id, COUNT(DISTINCT v.entry_id)
		FROM entry_field_values v JOIN entries e ON e.id = v.entry_id
		WHERE v.option_id IS NOT NULL AND `+listed+`
		GROUP BY v.option_id`, args...)
	if err != nil {
		return Facets{}, fmt.Errorf("count field options: %w", err)
	}
	defer options.Close()
	for options.Next() {
		var optionID int64
		var count int
		if err := options.Scan(&optionID, &count); err != nil {
			return Facets{}, fmt.Errorf("count field options: %w", err)
		}
		facets.Options[optionID] = count
	}
	if err := options.Err(); err != nil {
		return Facets{}, fmt.Errorf("count field options: %w", err)
	}

	tags, err := s.db.QueryContext(ctx, `
		SELECT t.name, COUNT(*) AS uses
		FROM tags t
		JOIN entry_tags et ON et.tag_id = t.id
		JOIN entries e ON e.id = et.entry_id
		WHERE `+listed+`
		GROUP BY t.id
		ORDER BY uses DESC, t.name
		LIMIT ?`, append(args, tagLimit)...)
	if err != nil {
		return Facets{}, fmt.Errorf("count tags: %w", err)
	}
	defer tags.Close()
	for tags.Next() {
		var tag TagCount
		if err := tags.Scan(&tag.Name, &tag.Entries); err != nil {
			return Facets{}, fmt.Errorf("count tags: %w", err)
		}
		facets.Tags = append(facets.Tags, tag)
	}
	if err := tags.Err(); err != nil {
		return Facets{}, fmt.Errorf("count tags: %w", err)
	}
	return facets, nil
}
