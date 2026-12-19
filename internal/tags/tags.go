// Package tags handles the free-form tags of entries: normalising what
// people type, storing the tags of an entry and suggesting existing tags
// while typing.
package tags

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Limits for tags.
const (
	MaxLen      = 40 // characters per tag
	MaxPerEntry = 20
	// MaxSuggestions bounds what Suggest returns.
	MaxSuggestions = 8
)

// extraChars are the characters a tag may contain besides letters, digits
// and single spaces.
const extraChars = "-_.+#"

// Normalize brings one tag into its stored form: lower case, trimmed, inner
// whitespace collapsed to single spaces, a leading "#" dropped. ok is false
// when nothing usable is left or the tag contains other characters.
func Normalize(raw string) (tag string, ok bool) {
	tag = strings.ToLower(strings.Join(strings.Fields(raw), " "))
	tag = strings.TrimSpace(strings.TrimLeft(tag, "#"))
	if tag == "" || utf8.RuneCountInString(tag) > MaxLen {
		return "", false
	}
	for _, r := range tag {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && !strings.ContainsRune(extraChars, r) {
			return "", false
		}
	}
	return tag, true
}

// Split cuts typed input into its parts at commas and line breaks. Empty
// parts are dropped, the rest is returned as typed.
func Split(input string) []string {
	var parts []string
	for _, part := range strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// Parse turns typed input ("Redstone, iron farm, #1.21") into normalised
// tags without duplicates, in the order typed. Problems are reported under
// the form field "tags".
func Parse(input string) ([]string, error) {
	var tags []string
	seen := map[string]bool{}
	for _, part := range Split(input) {
		tag, ok := Normalize(part)
		if !ok {
			return nil, validation.Errors{"tags": fmt.Sprintf(
				"%q does not work as a tag. Use letters, digits, spaces and %s, at most %d characters.",
				shorten(part), strings.Join(strings.Split(extraChars, ""), " "), MaxLen)}
		}
		if !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	if len(tags) > MaxPerEntry {
		return nil, validation.Errors{"tags": fmt.Sprintf("Use at most %d tags.", MaxPerEntry)}
	}
	return tags, nil
}

// shorten keeps error messages readable when someone pastes a long text.
func shorten(s string) string {
	const limit = 30
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + "…"
}

// Set replaces the tags of an entry with the given normalised tags (as
// returned by Parse) and drops tags no entry uses any more. It is meant to
// run inside the transaction that saves the entry.
func Set(ctx context.Context, q *store.Queries, entryID int64, tags []string) error {
	if err := q.DeleteEntryTags(ctx, entryID); err != nil {
		return fmt.Errorf("clear entry tags: %w", err)
	}
	for position, tag := range tags {
		id, err := q.UpsertTag(ctx, tag)
		if err != nil {
			return fmt.Errorf("store tag: %w", err)
		}
		if err := q.AddEntryTag(ctx, store.AddEntryTagParams{EntryID: entryID, TagID: id, Position: int64(position)}); err != nil {
			return fmt.Errorf("tag entry: %w", err)
		}
	}
	if _, err := q.DeleteUnusedTags(ctx); err != nil {
		return fmt.Errorf("remove unused tags: %w", err)
	}
	return nil
}

// OfEntry returns the tags of an entry in the order they were entered.
func OfEntry(ctx context.Context, q *store.Queries, entryID int64) ([]string, error) {
	tags, err := q.ListEntryTags(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry tags: %w", err)
	}
	return tags, nil
}

// Service answers questions about tags across entries.
type Service struct {
	db *sql.DB
	q  *store.Queries
}

// NewService creates a Service.
func NewService(conn *sql.DB) *Service {
	return &Service{db: conn, q: store.New(conn)}
}

// Cleanup removes tags that no entry uses any more (for example after an
// entry was deleted) and returns how many were removed.
func (s *Service) Cleanup(ctx context.Context) (int64, error) {
	n, err := s.q.DeleteUnusedTags(ctx)
	if err != nil {
		return 0, fmt.Errorf("remove unused tags: %w", err)
	}
	return n, nil
}

// Suggestion is an existing tag offered while typing.
type Suggestion struct {
	Name string
	Uses int64 // entries carrying the tag, among those the person may list
}

// Suggest returns existing tags that start with prefix, most used first.
// Tags in exclude are left out.
//
// Only tags of entries the person may list are considered (categoryIDs are
// the categories visible to them, scope their entry scope): a tag that is
// used solely on someone else's private entry never shows up, so tag names
// cannot leak what is hidden.
func (s *Service) Suggest(ctx context.Context, categoryIDs []int64, scope authz.EntryScope, prefix string, exclude []string) ([]Suggestion, error) {
	prefix, _ = Normalize(prefix) // an unusable prefix suggests the most used tags
	listed, args := scope.ListedSQL("e", categoryIDs)
	skip := make(map[string]bool, len(exclude))
	for _, tag := range exclude {
		skip[tag] = true
	}
	query := `SELECT t.name, COUNT(*) AS uses
		FROM tags t
		JOIN entry_tags et ON et.tag_id = t.id
		JOIN entries e ON e.id = et.entry_id
		WHERE t.name LIKE ? ESCAPE '\' AND ` + listed + `
		GROUP BY t.id
		ORDER BY uses DESC, t.name
		LIMIT ?`
	args = append([]any{escapeLike(prefix) + "%"}, args...)
	args = append(args, MaxSuggestions+len(skip))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("suggest tags: %w", err)
	}
	defer rows.Close()
	suggestions := make([]Suggestion, 0, MaxSuggestions)
	for rows.Next() {
		var item Suggestion
		if err := rows.Scan(&item.Name, &item.Uses); err != nil {
			return nil, fmt.Errorf("suggest tags: %w", err)
		}
		if !skip[item.Name] && len(suggestions) < MaxSuggestions {
			suggestions = append(suggestions, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("suggest tags: %w", err)
	}
	return suggestions, nil
}

// escapeLike makes text literal inside a LIKE pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
