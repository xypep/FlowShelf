// Package transfer moves content in and out of FlowShelf as ZIP files in the
// native format: a manifest (flowshelf.json) and the stored content.
//
// There are three kinds of export. An entry or a category export describes
// its content in the manifest and carries every file once under
// files/<sha256> and every text under texts/<sha256>.txt; it holds no
// account data and is imported through the normal services, so every rule
// for new content applies. An instance export is a copy of the database
// (without sessions) plus all stored files; it is confidential and only
// restored on a new instance.
package transfer

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Format names the native format in every manifest; FormatVersion is the
// version this build writes and the highest it reads.
const (
	Format        = "flowshelf-export"
	FormatVersion = 1
	ManifestName  = "flowshelf.json"
	// DatabaseName is the database copy inside an instance export.
	DatabaseName = "database.sqlite"
	filesDir     = "files/"
	textsDir     = "texts/"
	// maxManifestBytes bounds what is read into memory from an archive.
	maxManifestBytes = 32 << 20
)

// Kind says what an export holds.
type Kind string

const (
	KindEntry    Kind = "entry"
	KindCategory Kind = "category"
	KindInstance Kind = "instance"
)

// Manifest describes an export.
type Manifest struct {
	Format    string    `json:"format"`
	Version   int       `json:"version"`
	Kind      Kind      `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
	// App is the FlowShelf version that wrote the export.
	App string `json:"app"`

	// Categories are the exported category (path "") and those below it,
	// parents before children (category exports only).
	Categories []Category `json:"categories,omitempty"`
	Entries    []Entry    `json:"entries,omitempty"`

	// Instance exports only.
	Confidential bool           `json:"confidential,omitempty"`
	Schema       int            `json:"schema,omitempty"`
	Counts       map[string]int `json:"counts,omitempty"`
}

// Category is one category of a category export. Path is relative to the
// exported category: "" for it, "sub/child" below it.
type Category struct {
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Slug        string   `json:"slug"`
	Description string   `json:"description,omitempty"`
	Visibility  string   `json:"visibility"`
	Roles       []string `json:"roles,omitempty"`
	// UploadLimit is the category's own size limit per file in bytes, 0
	// when it uses the one above.
	UploadLimit  int64   `json:"upload_limit,omitempty"`
	UploadTypes  string  `json:"upload_types,omitempty"`
	TextContents string  `json:"text_contents"`
	Fields       []Field `json:"fields,omitempty"`
}

// Field is a field definition of a category.
type Field struct {
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Unit     string   `json:"unit,omitempty"`
	Options  []string `json:"options,omitempty"`
}

// Entry is one entry with everything that belongs to its content.
type Entry struct {
	// Category is the path of the entry's category relative to the
	// exported one ("" in entry exports).
	Category          string       `json:"category"`
	Title             string       `json:"title"`
	Description       string       `json:"description,omitempty"`
	Visibility        string       `json:"visibility"`
	Status            string       `json:"status"`
	OriginalAuthor    string       `json:"original_author,omitempty"`
	SourceURL         string       `json:"source_url,omitempty"`
	License           string       `json:"license,omitempty"`
	AnonymousDownload bool         `json:"anonymous_download,omitempty"`
	KeepVersions      bool         `json:"keep_versions"`
	CreatedAt         time.Time    `json:"created_at"`
	UpdatedAt         time.Time    `json:"updated_at"`
	PublishedAt       *time.Time   `json:"published_at,omitempty"`
	Tags              []string     `json:"tags,omitempty"`
	Videos            []string     `json:"videos,omitempty"`
	Fields            []FieldValue `json:"fields,omitempty"`
	Images            []Image      `json:"images,omitempty"`
	// Versions run from the oldest to the current one.
	Versions []Version `json:"versions"`
}

// FieldValue is the value of one field, named by the field's label. Which
// member is set depends on the type.
type FieldValue struct {
	Field   string    `json:"field"`
	Type    string    `json:"type"`
	Text    string    `json:"text,omitempty"`
	Number  *float64  `json:"number,omitempty"`
	Bool    *bool     `json:"bool,omitempty"`
	Options []string  `json:"options,omitempty"`
	Size    []float64 `json:"size,omitempty"`
}

// Image is a picture of an entry; the first is the cover.
type Image struct {
	// Name is only used for the upload on import; pictures have no name.
	Name   string `json:"name"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
}

// Version is a version with its files and texts.
type Version struct {
	Label     string    `json:"label"`
	Changelog string    `json:"changelog,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Files     []File    `json:"files,omitempty"`
	Texts     []Text    `json:"texts,omitempty"`
}

// File is a file of a version.
type File struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Text is a text content of a version; its body is in File.
type Text struct {
	Title  string `json:"title,omitempty"`
	Format string `json:"format"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Error is a problem with an archive, worded for the person who chose it.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func problem(format string, args ...any) error { return &Error{Message: fmt.Sprintf(format, args...)} }

// Errors about the archive as a whole.
var (
	ErrNotAnExport = &Error{Message: "This is not a FlowShelf export. Choose a ZIP file exported from FlowShelf."}
	ErrNotEmpty    = &Error{Message: "This instance already has accounts. An instance export can only be restored on a new instance."}
)

func blobName(hash string) string { return filesDir + hash }
func textName(hash string) string { return textsDir + hash + ".txt" }

// Archive is an export opened for reading.
type Archive struct {
	Manifest Manifest
	zip      *zip.ReadCloser
	byName   map[string]*zip.File
}

// Open reads the archive at path and checks its manifest. kinds are the
// kinds the caller can handle.
func Open(path string, kinds ...Kind) (*Archive, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		if errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrAlgorithm) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrNotAnExport
		}
		return nil, fmt.Errorf("open archive: %w", err)
	}
	a := &Archive{zip: zr, byName: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		a.byName[f.Name] = f
	}
	if err := a.readManifest(kinds); err != nil {
		zr.Close()
		return nil, err
	}
	return a, nil
}

// Close releases the archive.
func (a *Archive) Close() error { return a.zip.Close() }

func (a *Archive) readManifest(kinds []Kind) error {
	f := a.byName[ManifestName]
	if f == nil {
		return ErrNotAnExport
	}
	if f.UncompressedSize64 > maxManifestBytes {
		return problem("The description of this export is larger than %d MB.", maxManifestBytes>>20)
	}
	rc, err := f.Open()
	if err != nil {
		return ErrNotAnExport
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxManifestBytes+1))
	if err != nil || len(data) > maxManifestBytes {
		return problem("The export is damaged: its description cannot be read.")
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil || m.Format != Format {
		return ErrNotAnExport
	}
	if m.Version < 1 || m.Version > FormatVersion {
		return problem("This export was made by a newer FlowShelf (format %d). Update this instance first.", m.Version)
	}
	known := false
	for _, k := range kinds {
		known = known || k == m.Kind
	}
	if !known {
		return problem("This is %s; it cannot be imported here.", kindPhrase(m.Kind))
	}
	a.Manifest = m
	return nil
}

func kindPhrase(k Kind) string {
	switch k {
	case KindEntry:
		return "the export of an entry"
	case KindCategory:
		return "the export of a category"
	case KindInstance:
		return "the export of a whole instance"
	}
	return "an export of an unknown kind"
}

// file returns the archive member name with the expected size. A missing
// or different member means a damaged export.
func (a *Archive) file(name string, size int64) (*zip.File, error) {
	f := a.byName[name]
	if f == nil || !strings.HasPrefix(name, filesDir) && !strings.HasPrefix(name, textsDir) && name != DatabaseName {
		return nil, problem("The export is damaged: %s is missing.", name)
	}
	if size >= 0 && f.UncompressedSize64 != uint64(size) {
		return nil, problem("The export is damaged: %s has the wrong size.", name)
	}
	return f, nil
}

// readText returns a text body of at most limit bytes.
func (a *Archive) readText(name string, size, limit int64) (string, error) {
	if size > limit {
		return "", problem("The export is damaged: %s is too large for a text.", name)
	}
	f, err := a.file(name, size)
	if err != nil {
		return "", err
	}
	rc, err := f.Open()
	if err != nil {
		return "", problem("The export is damaged: %s cannot be read.", name)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil || int64(len(data)) != size {
		return "", problem("The export is damaged: %s cannot be read.", name)
	}
	return string(data), nil
}
