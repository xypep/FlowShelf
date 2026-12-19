package entries

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/blueprint"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/validation"
)

// Limits for text contents.
const (
	// TextMaxBytes is the size of one text.
	TextMaxBytes = blueprint.MaxStringBytes
	// TextTitleMaxLen is the length of the optional title of a text.
	TextTitleMaxLen = 80
	// MaxTexts is how many texts one version can hold.
	MaxTexts = 20
	// textPreviewChars is how much of a text its page shows.
	textPreviewChars = 240
)

// Formats of text contents.
const (
	FormatPlain     = "plain"
	FormatBlueprint = "factorio-blueprint"
)

// Form controls text problems are reported on.
const (
	textsField      = "texts"
	textBodyField   = "text_body"
	textTitleField  = "text_title"
	textFormatField = "text_format"
)

// TextInput is a text added in a form.
type TextInput struct {
	Title  string
	Format string
	Body   string
}

// Text is a text content of an entry, without its body. Preview holds the
// start of the body where the page needs it.
type Text struct {
	ID        int64
	VersionID int64
	Title     string
	Format    string
	// Size is the length of the body in bytes.
	Size    int64
	Hash    string
	Preview string
	// Blueprint is what a blueprint string holds (format
	// FormatBlueprint only).
	Blueprint blueprint.Info
	CreatedAt int64
}

// IsBlueprint reports whether the text is a Factorio blueprint string.
func (t Text) IsBlueprint() bool { return t.Format == FormatBlueprint }

// Name is how the text is called on the page: its title, or what it is.
func (t Text) Name() string {
	switch {
	case t.Title != "":
		return t.Title
	case t.IsBlueprint() && t.Blueprint.Label != "":
		return t.Blueprint.Label
	case t.IsBlueprint():
		return t.Blueprint.Kind.Name()
	}
	return "Text"
}

// Truncated reports whether Preview is only the start of the text.
func (t Text) Truncated() bool { return int64(len(t.Preview)) < t.Size }

// newText is a TextInput that passed validation.
type newText struct {
	title, format, body, hash, meta string
}

// textChanges is what a form does to the texts of an entry.
type textChanges struct {
	add    []newText
	remove []int64
}

// FormatName names a format for people.
func FormatName(format string) string {
	if format == FormatBlueprint {
		return "Factorio blueprint"
	}
	return "Plain text"
}

// cleanBody normalises line endings and drops NUL bytes, leaving the text
// otherwise as it was typed.
func cleanBody(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = strings.ReplaceAll(body, "\x00", "")
	return strings.Trim(body, "\n")
}

// checkTextInputs cleans the texts a form adds and reports what is wrong
// with them. allowed says whether the category takes text contents.
func checkTextInputs(inputs []TextInput, allowed bool, errs validation.Errors) []newText {
	var out []newText
	for _, in := range inputs {
		title := collapse(in.Title)
		body := in.Body
		if strings.TrimSpace(body) == "" {
			if title != "" {
				errs.Add(textBodyField, "Enter the text, or clear its title.")
			}
			continue
		}
		if !allowed {
			errs.Add(textsField, "This category does not take text contents. Choose another category or remove the text.")
			return nil
		}
		if utf8.RuneCountInString(title) > TextTitleMaxLen {
			errs.Add(textTitleField, fmt.Sprintf("Use at most %d characters.", TextTitleMaxLen))
		}
		if len(body) > TextMaxBytes {
			errs.Add(textBodyField, fmt.Sprintf("This text is too large: use at most %d MB.", TextMaxBytes>>20))
			continue
		}
		if !utf8.ValidString(body) {
			errs.Add(textBodyField, "This text contains characters that are not text.")
			continue
		}
		text := newText{title: title, format: in.Format, meta: "{}"}
		switch in.Format {
		case FormatPlain:
			text.body = cleanBody(body)
		case FormatBlueprint:
			stored, info, err := blueprint.Parse(body)
			if err != nil {
				var problem *blueprint.Error
				if !errors.As(err, &problem) {
					// Packing JSON failed: nothing the member can fix.
					errs.Add(textBodyField, "This blueprint cannot be stored.")
					continue
				}
				errs.Add(textBodyField, problem.Error())
				continue
			}
			meta, err := json.Marshal(info)
			if err != nil {
				errs.Add(textBodyField, "This blueprint cannot be stored.")
				continue
			}
			text.body, text.meta = stored, string(meta)
		default:
			errs.Add(textFormatField, "Choose the format of the text.")
			continue
		}
		sum := sha256.Sum256([]byte(text.body))
		text.hash = hex.EncodeToString(sum[:])
		out = append(out, text)
	}
	return out
}

// checkTexts reads what the entry form does to the texts of the current
// version.
// lenient skips the category rule (the form has a bigger problem).
func checkTexts(ctx context.Context, q *store.Queries, node *categories.Node, versionID int64, in Input, lenient bool, errs validation.Errors) (textChanges, error) {
	allowed := lenient || node.TextsAllowed()
	changes := textChanges{add: checkTextInputs(in.Texts, allowed, errs)}
	var current []store.EntryText
	if versionID != 0 {
		var err error
		if current, err = q.ListVersionTexts(ctx, versionID); err != nil {
			return changes, fmt.Errorf("list version texts: %w", err)
		}
	}
	mine := map[int64]bool{}
	for _, text := range current {
		mine[text.ID] = true
	}
	removed := 0
	for _, id := range in.RemoveTexts {
		if mine[id] {
			changes.remove = append(changes.remove, id)
			mine[id] = false
			removed++
		}
	}
	if len(current)-removed+len(changes.add) > MaxTexts {
		errs.Add(textsField, fmt.Sprintf("A version can hold at most %d texts.", MaxTexts))
	}
	return changes, nil
}

// saveTexts applies text changes to a version.
func saveTexts(ctx context.Context, q *store.Queries, entryID, versionID int64, changes textChanges, now int64) error {
	for _, id := range changes.remove {
		if _, err := q.DeleteEntryText(ctx, store.DeleteEntryTextParams{ID: id, VersionID: versionID}); err != nil {
			return fmt.Errorf("remove entry text: %w", err)
		}
	}
	for _, text := range changes.add {
		_, err := q.AddEntryText(ctx, store.AddEntryTextParams{
			EntryID: entryID, VersionID: versionID, Title: text.title, Format: text.format,
			Body: text.body, Hash: text.hash, Meta: text.meta, Now: now,
		})
		if err != nil {
			return fmt.Errorf("store entry text: %w", err)
		}
	}
	return nil
}

// textOf turns a listed row into a Text.
func textOf(row store.ListEntryTextsRow) Text {
	text := Text{
		ID: row.ID, VersionID: row.VersionID, Title: row.Title, Format: row.Format,
		Size: row.Size, Hash: row.Hash, CreatedAt: row.CreatedAt,
	}
	if text.IsBlueprint() {
		// Written by checkTextInputs; a row that does not read shows no
		// details rather than failing the page.
		_ = json.Unmarshal([]byte(row.Meta), &text.Blueprint)
	}
	return text
}

// TextOf describes a text loaded with its body (see TextBody).
func TextOf(row store.EntryText) Text {
	return textOf(store.ListEntryTextsRow{
		ID: row.ID, EntryID: row.EntryID, VersionID: row.VersionID, Title: row.Title, Format: row.Format,
		Hash: row.Hash, Meta: row.Meta, Position: row.Position, CreatedAt: row.CreatedAt, Size: int64(len(row.Body)),
	})
}

// loadTexts lists the texts of all versions of an entry by version.
func loadTexts(ctx context.Context, q *store.Queries, entryID int64) (map[int64][]Text, error) {
	rows, err := q.ListEntryTexts(ctx, entryID)
	if err != nil {
		return nil, fmt.Errorf("list entry texts: %w", err)
	}
	byVersion := map[int64][]Text{}
	for _, row := range rows {
		byVersion[row.VersionID] = append(byVersion[row.VersionID], textOf(row))
	}
	return byVersion, nil
}

// addPreviews fills in the start of each text of a version.
func addPreviews(ctx context.Context, q *store.Queries, versionID int64, texts []Text) error {
	if len(texts) == 0 {
		return nil
	}
	rows, err := q.EntryTextPreviews(ctx, store.EntryTextPreviewsParams{Chars: textPreviewChars, VersionID: versionID})
	if err != nil {
		return fmt.Errorf("load text previews: %w", err)
	}
	preview := make(map[int64]string, len(rows))
	for _, row := range rows {
		preview[row.ID] = row.Preview
	}
	for i := range texts {
		texts[i].Preview = preview[texts[i].ID]
	}
	return nil
}

// TextBody returns one text of an entry with its body, for copying and
// downloading. The rules are those of the files (see File).
func (s *Service) TextBody(ctx context.Context, subject authz.Subject, entryID, textID int64) (store.EntryText, error) {
	tree, err := categories.LoadTree(ctx, s.q)
	if err != nil {
		return store.EntryText{}, err
	}
	entry, err := visible(ctx, s.q, tree, subject, entryID)
	if err != nil {
		return store.EntryText{}, err
	}
	text, err := s.q.GetEntryText(ctx, store.GetEntryTextParams{ID: textID, EntryID: entryID})
	if errors.Is(err, sql.ErrNoRows) {
		return store.EntryText{}, ErrNotFound
	}
	if err != nil {
		return store.EntryText{}, fmt.Errorf("load entry text: %w", err)
	}
	if !authz.CanDownloadFrom(subject, facts(entry), tree.ByID(entry.CategoryID).Audience) {
		return store.EntryText{}, ErrSignInRequired
	}
	return text, nil
}
