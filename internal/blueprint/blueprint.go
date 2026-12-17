// Package blueprint reads Factorio blueprint strings: it checks that a
// pasted string is one, and tells what it holds (label, blueprint or book,
// how many blueprints and entities, the game version). It does not draw
// blueprints.
//
// A blueprint string is a version byte ("0") followed by base64 of zlib
// compressed JSON. The JSON itself (as Factorio 2.0 exports it) is accepted
// too and turned into a string, so what is stored can always be pasted into
// the game.
package blueprint

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits. A string is at most MaxStringBytes long; what it unpacks to is
// at most MaxJSONBytes (a small string can unpack to a lot: zip bomb).
const (
	MaxStringBytes = 2 << 20
	MaxJSONBytes   = 20 << 20
	// labelMaxLen cuts labels for display.
	labelMaxLen = 200
)

// Error is a problem with a pasted string, worded for the person who
// pasted it.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func problem(format string, args ...any) error { return &Error{msg: fmt.Sprintf(format, args...)} }

// Problems Parse reports. Each is an *Error.
var (
	ErrEmpty            = problem("Paste a blueprint string.")
	ErrTooLarge         = problem("This blueprint string is too large: use at most %d MB.", MaxStringBytes>>20)
	ErrUnpackedTooLarge = problem("This blueprint unpacks to more than %d MB, which is more than this archive takes.", MaxJSONBytes>>20)
	ErrNotBase64        = problem("This is not a blueprint string: after the leading 0 it should only hold base64 text. Copy it again from the game.")
	ErrIncomplete       = problem("This blueprint string is incomplete: its end is missing. Copy all of it from the game.")
	ErrNotCompressed    = problem("This blueprint string is damaged: its data cannot be unpacked. Copy it again from the game.")
	ErrNotJSON          = problem("This blueprint string is damaged: what it unpacks to is not readable. Copy it again from the game.")
	ErrNothingInside    = problem("This string holds no blueprint, blueprint book or planner.")
)

// Kind is what a string holds at its top.
type Kind string

const (
	KindBlueprint      Kind = "blueprint"
	KindBook           Kind = "blueprint_book"
	KindUpgrade        Kind = "upgrade_planner"
	KindDeconstruction Kind = "deconstruction_planner"
)

// Name is the kind as the game calls it.
func (k Kind) Name() string {
	switch k {
	case KindBook:
		return "Blueprint book"
	case KindUpgrade:
		return "Upgrade planner"
	case KindDeconstruction:
		return "Deconstruction planner"
	}
	return "Blueprint"
}

// Info is what a blueprint string holds.
type Info struct {
	Kind  Kind   `json:"kind"`
	Label string `json:"label,omitempty"`
	// Blueprints counts the blueprints inside, books within books
	// included (1 for a single blueprint, 0 for a planner).
	Blueprints int `json:"blueprints"`
	// Entities counts the entities of all those blueprints.
	Entities int `json:"entities"`
	// GameVersion is the version of the game that made it ("2.0.28"),
	// empty when the string does not say.
	GameVersion string `json:"game_version,omitempty"`
}

// Parse checks a pasted blueprint string (or blueprint JSON) and returns
// the string to store, without line breaks or spaces, and what it holds.
func Parse(pasted string) (string, Info, error) {
	if len(pasted) > MaxStringBytes {
		return "", Info{}, ErrTooLarge
	}
	text := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, pasted)
	if text == "" {
		return "", Info{}, ErrEmpty
	}
	if text[0] == '{' {
		return fromJSON(strings.TrimSpace(pasted))
	}
	if text[0] != '0' {
		if text[0] >= '1' && text[0] <= '9' {
			return "", Info{}, problem("This blueprint string uses format %c, which this archive does not know yet.", text[0])
		}
		return "", Info{}, ErrNotBase64
	}
	packed, err := base64.StdEncoding.DecodeString(text[1:])
	if err != nil {
		if onlyBase64(text[1:]) {
			return "", Info{}, ErrIncomplete // the right letters, cut short
		}
		return "", Info{}, ErrNotBase64
	}
	unpacked, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		return "", Info{}, ErrNotCompressed
	}
	defer unpacked.Close()
	info, err := read(unpacked)
	if err != nil {
		return "", Info{}, err
	}
	return text, info, nil
}

// onlyBase64 reports whether s holds nothing but letters of base64.
func onlyBase64(s string) bool {
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/' || r == '=') {
			return false
		}
	}
	return s != ""
}

// fromJSON accepts blueprint JSON and packs it the way the game does.
func fromJSON(raw string) (string, Info, error) {
	info, err := read(strings.NewReader(raw))
	if err != nil {
		return "", Info{}, err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(raw)); err != nil {
		return "", Info{}, ErrNotJSON
	}
	var packed bytes.Buffer
	w, err := zlib.NewWriterLevel(&packed, zlib.BestCompression)
	if err != nil {
		return "", Info{}, fmt.Errorf("pack blueprint: %w", err)
	}
	if _, err := w.Write(compact.Bytes()); err != nil {
		return "", Info{}, fmt.Errorf("pack blueprint: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", Info{}, fmt.Errorf("pack blueprint: %w", err)
	}
	text := "0" + base64.StdEncoding.EncodeToString(packed.Bytes())
	if len(text) > MaxStringBytes {
		return "", Info{}, ErrTooLarge
	}
	return text, info, nil
}

// document is the top of a blueprint string, and also an item of a book.
// Only what Info needs is decoded; entities are counted, not kept.
type document struct {
	Blueprint      *item `json:"blueprint"`
	Book           *book `json:"blueprint_book"`
	Upgrade        *item `json:"upgrade_planner"`
	Deconstruction *item `json:"deconstruction_planner"`
}

type item struct {
	Label    string     `json:"label"`
	Version  uint64     `json:"version"`
	Entities []struct{} `json:"entities"`
}

type book struct {
	Label      string     `json:"label"`
	Version    uint64     `json:"version"`
	Blueprints []document `json:"blueprints"`
}

// read decodes the JSON, never more than MaxJSONBytes of it. All of it is
// unpacked before the JSON is read, so a damaged stream (its checksum) is
// told apart from JSON that does not fit.
func read(r io.Reader) (Info, error) {
	raw, err := io.ReadAll(&capped{r: r, left: MaxJSONBytes})
	switch {
	case errors.Is(err, errCapped):
		return Info{}, ErrUnpackedTooLarge
	case errors.Is(err, io.ErrUnexpectedEOF):
		return Info{}, ErrIncomplete // the stream stops early: cut short
	case err != nil:
		return Info{}, ErrNotCompressed // checksum, corrupt or cut-off stream
	}
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Info{}, ErrNotJSON
	}
	info, ok := summarize(doc)
	if !ok {
		return Info{}, ErrNothingInside
	}
	return info, nil
}

// summarize counts what a document holds.
func summarize(doc document) (Info, bool) {
	var info Info
	var version uint64
	switch {
	case doc.Blueprint != nil:
		info = Info{Kind: KindBlueprint, Label: doc.Blueprint.Label, Blueprints: 1, Entities: len(doc.Blueprint.Entities)}
		version = doc.Blueprint.Version
	case doc.Book != nil:
		info = Info{Kind: KindBook, Label: doc.Book.Label}
		version = doc.Book.Version
		for _, inside := range doc.Book.Blueprints {
			if sub, ok := summarize(inside); ok {
				info.Blueprints += sub.Blueprints
				info.Entities += sub.Entities
			}
		}
	case doc.Upgrade != nil:
		info = Info{Kind: KindUpgrade, Label: doc.Upgrade.Label}
		version = doc.Upgrade.Version
	case doc.Deconstruction != nil:
		info = Info{Kind: KindDeconstruction, Label: doc.Deconstruction.Label}
		version = doc.Deconstruction.Version
	default:
		return Info{}, false
	}
	info.Label = cleanLabel(info.Label)
	info.GameVersion = gameVersion(version)
	return info, true
}

// gameVersion reads the game's packed version number: four 16-bit parts,
// major, minor, patch, build. The build is left out.
func gameVersion(v uint64) string {
	if v == 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", v>>48, (v>>32)&0xffff, (v>>16)&0xffff)
}

// cleanLabel makes a label safe to show on one line.
func cleanLabel(label string) string {
	label = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, label)
	label = strings.Join(strings.Fields(label), " ")
	if utf8.RuneCountInString(label) > labelMaxLen {
		label = string([]rune(label)[:labelMaxLen-1]) + "…"
	}
	return label
}

var errCapped = errors.New("unpacked data over the limit")

// capped reads at most left bytes and fails when there is more.
type capped struct {
	r    io.Reader
	left int64
}

func (c *capped) Read(p []byte) (int, error) {
	if c.left <= 0 {
		// One more byte tells "exactly at the limit" from "over it".
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			return 0, errCapped
		}
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}
