// Package search keeps the full-text index of entries (SQLite FTS5) and
// turns what people type into a safe query. Who may find which entry is
// not decided here: the caller joins the index with the entries and
// applies the listing rule of authz.
package search

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits for a search query.
const (
	MaxQueryLen = 100
	maxTerms    = 8
)

// Table is the name of the FTS5 table; its rowid is the entry ID.
const Table = "entry_search"

// Markers frame a hit inside a snippet. They are control characters, which
// never occur in indexed text (see clean).
const (
	hitStart = "\x02"
	hitEnd   = "\x03"
)

// Relevance orders hits, best first: a word in the title counts most,
// then tags, author names and the description.
const Relevance = "bm25(" + Table + ", 10.0, 1.0, 5.0, 3.0)"

// Snippet is the SQL expression for a short piece of the description
// around the hits (see Segments).
const Snippet = "snippet(" + Table + ", 1, char(2), char(3), '…', 24)"

// Document is what is indexed for one entry.
type Document struct {
	Title string
	// Description is plain text, not Markdown.
	Description string
	Tags        []string
	// Authors are the names an entry can be found by: its owner and the
	// original author.
	Authors []string
}

// Execer is the part of *sql.DB and *sql.Tx the index needs for writing.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Index stores or replaces the document of an entry.
func Index(ctx context.Context, db Execer, entryID int64, doc Document) error {
	if err := Remove(ctx, db, entryID); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx,
		"INSERT INTO "+Table+" (rowid, title, description, tags, author) VALUES (?, ?, ?, ?, ?)",
		entryID, clean(doc.Title), clean(doc.Description), clean(joinNames(doc.Tags)), clean(joinNames(doc.Authors)))
	if err != nil {
		return fmt.Errorf("index entry %d: %w", entryID, err)
	}
	return nil
}

// Remove drops the document of an entry.
func Remove(ctx context.Context, db Execer, entryID int64) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM "+Table+" WHERE rowid = ?", entryID); err != nil {
		return fmt.Errorf("remove entry %d from the search index: %w", entryID, err)
	}
	return nil
}

// Clear empties the index.
func Clear(ctx context.Context, db Execer) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM "+Table); err != nil {
		return fmt.Errorf("clear the search index: %w", err)
	}
	return nil
}

// joinNames separates names so that a phrase never matches across two of them.
func joinNames(names []string) string {
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			kept = append(kept, name)
		}
	}
	return strings.Join(kept, " \n ")
}

// clean drops the snippet markers from text that is about to be indexed.
func clean(s string) string {
	if !strings.ContainsAny(s, hitStart+hitEnd) {
		return s
	}
	return strings.NewReplacer(hitStart, " ", hitEnd, " ").Replace(s)
}

// Normalize trims a typed query to one line of at most MaxQueryLen characters.
func Normalize(query string) string {
	query = strings.Join(strings.FieldsFunc(query, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if utf8.RuneCountInString(query) > MaxQueryLen {
		query = strings.TrimSpace(string([]rune(query)[:MaxQueryLen]))
	}
	return query
}

// Match turns a typed query into an FTS5 MATCH expression: every word must
// occur, and a word also matches as the beginning of a longer one
// ("farm" finds "farms"). The result is empty when the query holds nothing
// searchable.
//
// Every word is passed as a quoted string, so nothing a person types is
// read as FTS5 syntax (operators, column filters, NEAR, ...).
func Match(query string) string {
	words := strings.FieldsFunc(Normalize(query), func(r rune) bool {
		return unicode.IsSpace(r) || r == '"'
	})
	terms := make([]string, 0, maxTerms)
	for _, word := range words {
		if len(terms) == maxTerms {
			break
		}
		if !strings.ContainsFunc(word, isTokenRune) {
			continue // punctuation only: the tokenizer would find no word in it
		}
		terms = append(terms, `"`+word+`"*`)
	}
	return strings.Join(terms, " ")
}

// isTokenRune reports whether the unicode61 tokenizer keeps r as part of a word.
func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// Segment is a piece of a snippet; Hit marks the words that matched.
type Segment struct {
	Text string
	Hit  bool
}

// Segments splits the result of the Snippet expression at its markers.
func Segments(snippet string) []Segment {
	var segments []Segment
	for snippet != "" {
		start := strings.Index(snippet, hitStart)
		if start < 0 {
			segments = append(segments, Segment{Text: snippet})
			break
		}
		if start > 0 {
			segments = append(segments, Segment{Text: snippet[:start]})
		}
		snippet = snippet[start+len(hitStart):]
		end := strings.Index(snippet, hitEnd)
		if end < 0 {
			end = len(snippet)
		}
		if end > 0 {
			segments = append(segments, Segment{Text: snippet[:end], Hit: true})
		}
		snippet = strings.TrimPrefix(snippet[end:], hitEnd)
	}
	return segments
}
