package transfer

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/version"
)

// Service exports and imports entries and categories.
type Service struct {
	db         *sql.DB
	q          *store.Queries
	entries    *entries.Service
	categories *categories.Service
	fields     *fields.Service
	uploads    *uploads.Service
	files      *storage.Store
	now        func() time.Time
}

// NewService creates the service on top of the services that own the data.
func NewService(conn *sql.DB, entryService *entries.Service, categoryService *categories.Service,
	fieldService *fields.Service, uploadService *uploads.Service, files *storage.Store) *Service {
	return &Service{
		db: conn, q: store.New(conn), entries: entryService, categories: categoryService,
		fields: fieldService, uploads: uploadService, files: files, now: time.Now,
	}
}

// Export is an export that has been checked and described; WriteTo sends
// it. Errors that depend on rights come up before anything is written.
type Export struct {
	Manifest Manifest
	// Name is the file name offered for download.
	Name string

	svc     *Service
	subject authz.Subject
	blobs   []member
	texts   []member
}

// member is content to put into the archive: a stored blob, or the body
// of a text of an entry.
type member struct {
	name           string
	hash           string
	entryID, text  int64
	compressStored bool
}

// WriteTo streams the archive. A failure midway leaves an incomplete ZIP
// behind; the caller should abort the response so it is not mistaken for a
// whole one.
func (x *Export) WriteTo(ctx context.Context, w io.Writer) error {
	zw := newWriter(w, x.svc.files, x.Manifest.CreatedAt)
	if err := zw.json(ManifestName, x.Manifest); err != nil {
		return err
	}
	for _, m := range x.texts {
		text, err := x.svc.entries.TextBody(ctx, x.subject, m.entryID, m.text)
		if err != nil {
			return fmt.Errorf("read text %d: %w", m.text, err)
		}
		if err := zw.text(m.name, text.Body); err != nil {
			return err
		}
	}
	for _, m := range x.blobs {
		if err := zw.blob(m.name, m.hash, m.compressStored); err != nil {
			return err
		}
	}
	return zw.close()
}

func (s *Service) newManifest(kind Kind) Manifest {
	return Manifest{Format: Format, Version: FormatVersion, Kind: kind, CreatedAt: s.now().UTC().Truncate(time.Second), App: version.Version}
}

// PrepareEntry describes the export of one entry: whoever may download its
// files may export it, with all versions, pictures and texts.
func (s *Service) PrepareEntry(ctx context.Context, subject authz.Subject, entryID int64) (*Export, error) {
	e, err := s.entries.Get(ctx, subject, entryID)
	if err != nil {
		return nil, err
	}
	if !e.CanDownload {
		if subject.UserID == 0 {
			return nil, entries.ErrSignInRequired
		}
		return nil, entries.ErrForbidden
	}
	x := &Export{Manifest: s.newManifest(KindEntry), svc: s, subject: subject}
	described, err := x.describe(e, "")
	if err != nil {
		return nil, err
	}
	x.Manifest.Entries = []Entry{described}
	x.Name = fileSlug(e.Title, "entry") + "-flowshelf.zip"
	return x, nil
}

// PrepareCategory describes the export of a category with everything
// below it: the categories with their settings and fields, and every entry
// filed in them, whoever owns it. Only those who manage categories may
// export one (they are also the ones who can import it).
func (s *Service) PrepareCategory(ctx context.Context, subject authz.Subject, categoryID int64) (*Export, error) {
	if !authz.Can(subject, authz.ManageCategories) {
		return nil, entries.ErrForbidden
	}
	tree, err := s.categories.Tree(ctx)
	if err != nil {
		return nil, err
	}
	root := tree.ByID(categoryID)
	if root == nil {
		return nil, entries.ErrNotFound
	}
	x := &Export{Manifest: s.newManifest(KindCategory), svc: s, subject: subject}
	var walk func(n *categories.Node) error
	walk = func(n *categories.Node) error {
		rel := relativePath(root, n)
		described, err := s.describeCategory(ctx, n, rel)
		if err != nil {
			return err
		}
		x.Manifest.Categories = append(x.Manifest.Categories, described)
		ids, err := s.q.ListCategoryEntryIDs(ctx, n.ID)
		if err != nil {
			return fmt.Errorf("list entries of category %d: %w", n.ID, err)
		}
		for _, id := range ids {
			e, err := s.entries.Get(ctx, subject, id)
			if err != nil {
				return fmt.Errorf("load entry %d: %w", id, err)
			}
			entry, err := x.describe(e, rel)
			if err != nil {
				return err
			}
			x.Manifest.Entries = append(x.Manifest.Entries, entry)
		}
		for _, child := range n.Children {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	x.Name = fileSlug(root.Name, "category") + "-category-flowshelf.zip"
	return x, nil
}

func relativePath(root, n *categories.Node) string {
	if n.ID == root.ID {
		return ""
	}
	return strings.TrimPrefix(n.Path, root.Path+"/")
}

func (s *Service) describeCategory(ctx context.Context, n *categories.Node, rel string) (Category, error) {
	c := Category{
		Path: rel, Name: n.Name, Slug: n.Slug, Description: n.Description,
		Visibility: string(n.Visibility), Roles: n.Roles, UploadTypes: n.UploadTypes, TextContents: n.TextContents,
	}
	if n.UploadMaxBytes != nil {
		c.UploadLimit = *n.UploadMaxBytes
	}
	own, err := s.fields.Own(ctx, n.ID)
	if err != nil {
		return Category{}, err
	}
	for _, f := range own {
		field := Field{Label: f.Label, Type: string(f.Type), Required: f.Required, Unit: f.Unit}
		for _, o := range f.Options {
			field.Options = append(field.Options, o.Label)
		}
		c.Fields = append(c.Fields, field)
	}
	return c, nil
}

// describe turns a loaded entry into its manifest form and notes the
// content the archive must carry.
func (x *Export) describe(e entries.Entry, category string) (Entry, error) {
	out := Entry{
		Category: category, Title: e.Title, Description: e.Description,
		Visibility: string(e.Visibility), Status: string(e.Status),
		OriginalAuthor: e.OriginalAuthor, SourceURL: e.SourceUrl, License: e.License,
		AnonymousDownload: e.AnonymousDownload, KeepVersions: e.KeepVersions,
		CreatedAt: unix(e.CreatedAt), UpdatedAt: unix(e.UpdatedAt),
		Tags: e.Tags, Videos: e.Videos,
	}
	if e.PublishedAt != nil {
		at := unix(*e.PublishedAt)
		out.PublishedAt = &at
	}
	for _, f := range e.Fields {
		if v, ok := e.Values[f.ID]; ok {
			out.Fields = append(out.Fields, fieldValue(f, v))
		}
	}
	for i, img := range e.Images {
		name := blobName(img.BlobHash)
		out.Images = append(out.Images, Image{
			Name: fmt.Sprintf("picture-%d%s", i+1, x.svc.pictureExt(img.BlobHash)),
			File: name, Size: img.Size, SHA256: img.BlobHash, Width: img.Width, Height: img.Height,
		})
		x.blobs = append(x.blobs, member{name: name, hash: img.BlobHash})
	}
	for i := len(e.Versions) - 1; i >= 0; i-- {
		v := e.Versions[i]
		version := Version{Label: v.Label, Changelog: v.Changelog, CreatedAt: unix(v.CreatedAt)}
		for _, f := range v.Files {
			name := blobName(f.BlobHash)
			version.Files = append(version.Files, File{Name: f.Name, File: name, Size: f.Size, SHA256: f.BlobHash})
			x.blobs = append(x.blobs, member{name: name, hash: f.BlobHash})
		}
		for _, t := range v.Texts {
			name := textName(t.Hash)
			version.Texts = append(version.Texts, Text{Title: t.Title, Format: t.Format, File: name, Size: t.Size, SHA256: t.Hash})
			x.texts = append(x.texts, member{name: name, entryID: e.ID, text: t.ID})
		}
		out.Versions = append(out.Versions, version)
	}
	return out, nil
}

func fieldValue(f fields.Field, v fields.Value) FieldValue {
	out := FieldValue{Field: f.Label, Type: string(f.Type)}
	switch f.Type {
	case store.FieldText:
		out.Text = v.Text
	case store.FieldNumber:
		n := v.Number
		out.Number = &n
	case store.FieldBool:
		b := v.Bool
		out.Bool = &b
	case store.FieldSelect, store.FieldMultiSelect:
		for _, id := range v.Options {
			if o, ok := f.Option(id); ok {
				out.Options = append(out.Options, o.Label)
			}
		}
	case store.FieldDimensions:
		out.Size = []float64{v.Size[0], v.Size[1]}
		if v.Size[2] != 0 {
			out.Size = append(out.Size, v.Size[2])
		}
	}
	return out
}

// pictureExt names the picture format by its first bytes, so the upload on
// import passes the check of file endings. Unknown content gets ".jpg";
// the import then reads the actual picture anyway.
func (s *Service) pictureExt(hash string) string {
	f, err := s.files.Open(hash)
	if err != nil {
		return ".jpg"
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G'}):
		return ".png"
	case bytes.HasPrefix(head, []byte("GIF8")):
		return ".gif"
	case len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")):
		return ".webp"
	case len(head) >= 12 && bytes.Equal(head[4:8], []byte("ftyp")) && (bytes.Equal(head[8:12], []byte("avif")) || bytes.Equal(head[8:12], []byte("avis"))):
		return ".avif"
	}
	return ".jpg"
}

func unix(sec int64) time.Time { return time.Unix(sec, 0).UTC() }

// fileSlug makes a file name part from a title.
func fileSlug(title, fallback string) string {
	if slug := categories.Slugify(title); slug != "" {
		return slug
	}
	return fallback
}
