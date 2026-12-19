package transfer

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/blueprint"
	"github.com/xypep/flowshelf/internal/categories"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/fields"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/migrations"
)

var ctx = context.Background()

// pngPictures reads width and height from a PNG header: enough to accept
// picture uploads without libvips.
type pngPictures struct{}

func (pngPictures) Available() error { return nil }

func (pngPictures) Probe(_ context.Context, path string) (images.Info, error) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 24 || !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}) {
		return images.Info{}, images.ErrNotAnImage
	}
	return images.Info{Width: int(binary.BigEndian.Uint32(data[16:20])), Height: int(binary.BigEndian.Uint32(data[20:24]))}, nil
}

// fakePNG is a PNG signature and header of the given size; the probe
// above needs nothing more.
func fakePNG(w, h uint32, salt byte) []byte {
	b := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	b = binary.BigEndian.AppendUint32(b, w)
	b = binary.BigEndian.AppendUint32(b, h)
	return append(b, 8, 2, 0, 0, 0, salt)
}

// instance is one FlowShelf with its own database and file store.
type instance struct {
	t       *testing.T
	conn    *sql.DB
	files   *storage.Store
	cats    *categories.Service
	fields  *fields.Service
	entries *entries.Service
	uploads *uploads.Service
	svc     *Service
	inst    *Instance
	dir     string
}

func newInstance(t *testing.T) *instance {
	t.Helper()
	conn := testutil.NewDB(t)
	i := &instance{t: t, conn: conn, dir: t.TempDir()}
	i.files = storage.New(i.dir, conn)
	i.cats = categories.NewService(conn)
	i.fields = fields.NewService(conn)
	i.entries = entries.NewService(conn)
	i.uploads = uploads.NewService(conn, i.files, 50<<20)
	i.uploads.AcceptPictures(pngPictures{})
	i.entries.LimitFiles(i.uploads.RulesIn)
	i.svc = NewService(conn, i.entries, i.cats, i.fields, i.uploads, i.files)
	i.inst = NewInstance(conn, i.files, migrations.FS)
	return i
}

func (i *instance) user(name, role string, level authz.Level) authz.Subject {
	i.t.Helper()
	res, err := i.conn.Exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at)
		VALUES (?, '$argon2id$fake-'||?, 'active', ?, 1, 1)`, name, name, role)
	if err != nil {
		i.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return authz.Subject{UserID: id, RoleKey: role, Level: level}
}

func (i *instance) upload(who authz.Subject, categoryID int64, name string, content []byte) string {
	i.t.Helper()
	var up uploads.Upload
	var err error
	if strings.HasSuffix(name, ".png") && categoryID == 0 {
		up, err = i.uploads.CreatePicture(ctx, who, name, int64(len(content)))
	} else {
		up, err = i.uploads.CreateIn(ctx, who, categoryID, name, int64(len(content)))
	}
	if err != nil {
		i.t.Fatalf("create upload %s: %v", name, err)
	}
	if !up.Complete {
		if up, err = i.uploads.Append(ctx, who, up.ID, 0, bytes.NewReader(content)); err != nil || !up.Complete {
			i.t.Fatalf("append %s: %v", name, err)
		}
	}
	return up.ID
}

func (i *instance) category(p categories.Params) int64 {
	i.t.Helper()
	c, err := i.cats.Create(ctx, p)
	if err != nil {
		i.t.Fatalf("create category %s: %v", p.Name, err)
	}
	return c.ID
}

func (i *instance) field(categoryID int64, label string, typ store.FieldType, options ...string) fields.Field {
	i.t.Helper()
	f, err := i.fields.Define(ctx, categoryID, fields.Params{Label: label, Type: typ, Options: options, Unit: unitOf(typ)})
	if err != nil {
		i.t.Fatalf("define field %s: %v", label, err)
	}
	return f
}

func unitOf(typ store.FieldType) string {
	if typ == store.FieldDimensions {
		return "blocks"
	}
	return ""
}

func optionID(f fields.Field, label string) string {
	for _, o := range f.Options {
		if o.Label == label {
			return fmt.Sprint(o.ID)
		}
	}
	return ""
}

func blueprintString(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "blueprint", "testdata", "book.txt"))
	if err != nil {
		t.Fatal(err)
	}
	stored, _, err := blueprint.Parse(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

// source is an instance with content of every sort: fields of all types,
// pictures, several versions with files and texts, a subcategory with a
// rule of its own, and entries of two owners in several states.
type source struct {
	*instance
	root, ulli        authz.Subject
	games, factorio   int64
	farm, bus, secret int64
	version, mods     fields.Field
	height, tileable  fields.Field
	notes, size       fields.Field
}

func newSource(t *testing.T) *source {
	s := &source{instance: newInstance(t)}
	s.root = s.user("root", store.RoleAdmin, authz.Admin)
	s.ulli = s.user("ulli", store.RoleUploader, authz.Uploader)
	s.games = s.category(categories.Params{Name: "Games", Description: "All the games.", Visibility: store.CategoryInherit,
		UploadLimit: "20 MB", UploadTypes: "zip, txt, md", TextContents: categories.TextsOn})
	s.factorio = s.category(categories.Params{Name: "Factorio", ParentID: &s.games, Visibility: store.CategoryRoles,
		Roles: []string{store.RoleUploader}, TextContents: categories.TextsInherit})
	s.version = s.field(s.games, "Version", store.FieldSelect, "1.20", "1.21")
	s.mods = s.field(s.games, "Mods", store.FieldMultiSelect, "Fabric", "Forge")
	s.height = s.field(s.games, "Height", store.FieldNumber)
	s.tileable = s.field(s.games, "Tileable", store.FieldBool)
	s.notes = s.field(s.games, "Notes", store.FieldText)
	s.size = s.field(s.games, "Size", store.FieldDimensions)
	s.field(s.factorio, "Planet", store.FieldText)

	// A published farm of ulli: two versions, pictures, texts, all fields.
	yes, keep := true, true
	form := url.Values{
		s.version.InputName(): {optionID(s.version, "1.21")},
		s.mods.InputName():    {optionID(s.mods, "Fabric"), optionID(s.mods, "Forge")},
		s.height.InputName():  {"24.5"}, s.tileable.InputName(): {"yes"}, s.notes.InputName(): {"needs villagers"},
		s.size.InputName() + "_w": {"16"}, s.size.InputName() + "_h": {"9"},
	}
	var err error
	s.farm, err = s.entries.Create(ctx, s.ulli, entries.Input{
		CategoryID: s.games, Title: "Iron farm", Description: "A **fast** farm.\n\nBuilt in 2026.",
		Visibility: store.EntryPublic, OriginalAuthor: "Mumbo", SourceURL: "https://example.org/farm", License: "CC-BY-4.0",
		AnonymousDownload: &yes, KeepVersions: &keep, Tags: "iron, farm, compact",
		Videos: "https://youtu.be/dQw4w9WgXcQ", Form: form, Publish: true,
		Uploads:      []string{s.upload(s.ulli, s.games, "farm.zip", []byte("PK first build")), s.upload(s.ulli, s.games, "readme.txt", []byte("read me"))},
		Images:       []string{s.upload(s.ulli, 0, "front.png", fakePNG(640, 400, 1)), s.upload(s.ulli, 0, "side.png", fakePNG(300, 300, 2))},
		Texts:        []entries.TextInput{{Title: "Base", Format: entries.FormatBlueprint, Body: blueprintString(t)}},
		VersionLabel: "1.0", Changelog: "First.",
	})
	if err != nil {
		t.Fatalf("create farm: %v", err)
	}
	e, err := s.entries.Get(ctx, s.ulli, s.farm)
	if err != nil {
		t.Fatal(err)
	}
	var readme int64
	for _, f := range e.Files {
		if f.Name == "readme.txt" {
			readme = f.ID
		}
	}
	err = s.entries.AddVersion(ctx, s.ulli, s.farm, entries.VersionInput{
		Label: "2.0", Changelog: "Faster.", Keep: []int64{readme}, KeepTexts: []int64{e.Texts[0].ID},
		Uploads: []string{s.upload(s.ulli, s.games, "farm-v2.zip", []byte("PK second build"))},
		Texts:   []entries.TextInput{{Title: "Notes", Format: entries.FormatPlain, Body: "Line one\nLine two – ünïcode"}},
	})
	if err != nil {
		t.Fatalf("add version: %v", err)
	}
	// A draft of root in the subcategory, with only a text.
	s.bus, err = s.entries.Create(ctx, s.root, entries.Input{
		CategoryID: s.factorio, Title: "Main bus", Visibility: store.EntryUnlisted,
		Texts: []entries.TextInput{{Format: entries.FormatPlain, Body: "bus layout"}},
	})
	if err != nil {
		t.Fatalf("create bus: %v", err)
	}
	// A private entry of ulli in the subcategory without any content.
	s.secret, err = s.entries.Create(ctx, s.ulli, entries.Input{CategoryID: s.factorio, Title: "Secret", Visibility: store.EntryPrivate, Publish: true})
	if err != nil {
		t.Fatalf("create secret: %v", err)
	}
	// Distinct, fixed dates: the round trip has to carry them.
	s.exec(`UPDATE entries SET created_at = 1700000000 + id * 1000, updated_at = 1700000500 + id * 1000,
		published_at = CASE WHEN status = 'published' THEN 1700000200 + id * 1000 END`)
	s.exec(`UPDATE entry_versions SET created_at = 1700000100 + id * 10`)
	return s
}

func (i *instance) exec(query string, args ...any) {
	i.t.Helper()
	if _, err := i.conn.Exec(query, args...); err != nil {
		i.t.Fatal(err)
	}
}

// write streams an export into a file and returns its path.
func write(t *testing.T, x interface {
	WriteTo(context.Context, io.Writer) error
}) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.WriteTo(ctx, f); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// members reads every member of a ZIP except the manifest.
func members(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		if f.Name == ManifestName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(data)
	}
	return out
}

func sameContent(t *testing.T, what string, a, b any) {
	t.Helper()
	if !reflect.DeepEqual(a, b) {
		ja, _ := json.MarshalIndent(a, "", " ")
		jb, _ := json.MarshalIndent(b, "", " ")
		t.Errorf("%s differs after the round trip:\nfirst  %s\nsecond %s", what, ja, jb)
	}
}

func TestEntryRoundTrip(t *testing.T) {
	src := newSource(t)
	x, err := src.svc.PrepareEntry(ctx, src.ulli, src.farm)
	if err != nil {
		t.Fatal(err)
	}
	if x.Name != "iron-farm-flowshelf.zip" {
		t.Errorf("name = %q", x.Name)
	}
	first := write(t, x)

	// The manifest says everything about the entry.
	e := x.Manifest.Entries[0]
	if len(e.Versions) != 2 || e.Versions[0].Label != "1.0" || e.Versions[1].Label != "2.0" ||
		len(e.Versions[1].Files) != 2 || len(e.Versions[1].Texts) != 2 || len(e.Images) != 2 || e.Images[0].Name != "picture-1.png" ||
		len(e.Fields) != 6 || strings.Join(e.Tags, ",") != "iron,farm,compact" || e.Videos[0] != "dQw4w9WgXcQ" {
		t.Fatalf("manifest entry = %+v", e)
	}
	got := members(t, first)
	if len(got) != 7 { // 3 files, 2 pictures, 2 texts – readme and the blueprint only once
		t.Errorf("%d members: %v", len(got), keys(got))
	}
	if got[blobName(e.Versions[0].Files[0].SHA256)] != "PK first build" || got[textName(e.Versions[1].Texts[1].SHA256)] != "Line one\nLine two – ünïcode" {
		t.Errorf("members hold the wrong content: %v", keys(got))
	}

	// Into another instance with a category of the same fields.
	dst := newInstance(t)
	mia := dst.user("mia", store.RoleUploader, authz.Uploader)
	dst.user("other", store.RoleAdmin, authz.Admin)
	target := dst.category(categories.Params{Name: "Shared", Visibility: store.CategoryInherit, TextContents: categories.TextsOn})
	dst.field(target, "Version", store.FieldSelect, "1.19", "1.20", "1.21")
	dst.field(target, "Mods", store.FieldMultiSelect, "Fabric", "Forge")
	dst.field(target, "Height", store.FieldNumber)
	dst.field(target, "Tileable", store.FieldBool)
	dst.field(target, "Notes", store.FieldText)
	dst.field(target, "Size", store.FieldDimensions)
	report, err := dst.svc.ImportEntries(ctx, mia, first, target)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(report.Entries) != 1 || report.Entries[0].Title != "Iron farm" || len(report.Notes) != 0 {
		t.Fatalf("report = %+v", report)
	}
	imported, err := dst.entries.Get(ctx, mia, report.Entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if imported.OwnerID != mia.UserID || imported.CategoryID != target {
		t.Errorf("imported entry belongs to %d in %d", imported.OwnerID, imported.CategoryID)
	}

	// Exported again, it is the same entry with the same content.
	again, err := dst.svc.PrepareEntry(ctx, mia, imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := write(t, again)
	sameContent(t, "the entry", x.Manifest.Entries, again.Manifest.Entries)
	sameContent(t, "the archive members", got, members(t, second))
	// Content already stored is stored once: readme.txt and the blueprint
	// of version 2 are the ones of version 1.
	var blobs int
	if err := dst.conn.QueryRow(`SELECT COUNT(*) FROM blobs WHERE refs > 0`).Scan(&blobs); err != nil || blobs != 5 {
		t.Errorf("%d stored contents, want 5 (%v)", blobs, err)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestEntryImportIntoAnotherCategory(t *testing.T) {
	src := newSource(t)
	x, err := src.svc.PrepareEntry(ctx, src.ulli, src.farm)
	if err != nil {
		t.Fatal(err)
	}
	path := write(t, x)
	dst := newInstance(t)
	mia := dst.user("mia", store.RoleUploader, authz.Uploader)
	// Texts on, one field of another type, one select without the option,
	// one field named in other letter case.
	target := dst.category(categories.Params{Name: "Other", Visibility: store.CategoryInherit, TextContents: categories.TextsOn})
	dst.field(target, "Height", store.FieldText)
	dst.field(target, "Version", store.FieldSelect, "1.19")
	dst.field(target, "TILEABLE", store.FieldBool)
	report, err := dst.svc.ImportEntries(ctx, mia, path, target)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"“Iron farm”: the field “Version” does not fit this category; it was left out.",
		"“Iron farm”: the field “Mods” does not exist in this category; its value was left out.",
		"“Iron farm”: the field “Height” does not exist in this category; its value was left out.",
	}
	if len(report.Notes) < 3 || report.Notes[1] != want[1] || report.Notes[2] != want[2] {
		t.Errorf("notes = %q", report.Notes)
	}
	if !strings.Contains(report.Notes[0], "“Version” does not fit") || len(report.Notes) != 5 {
		t.Errorf("notes = %q", report.Notes)
	}
	imported, err := dst.entries.Get(ctx, mia, report.Entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.Values) != 1 {
		t.Errorf("values = %+v, want only Tileable", imported.Values)
	}

	// Where texts are not allowed, the import is refused with the reason.
	plain := dst.category(categories.Params{Name: "Plain", Visibility: store.CategoryInherit})
	_, err = dst.svc.ImportEntries(ctx, mia, path, plain)
	msg, ok := Problem(err)
	if !ok || !strings.Contains(msg, "text") {
		t.Errorf("import into a category without texts: %v (%q)", err, msg)
	}
	var left int
	if err := dst.conn.QueryRow(`SELECT COUNT(*) FROM uploads`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d uploads left behind after a refused import", left)
	}
	// File rules of the target apply.
	strict := dst.category(categories.Params{Name: "Strict", Visibility: store.CategoryInherit, UploadTypes: "png", TextContents: categories.TextsOn})
	_, err = dst.svc.ImportEntries(ctx, mia, path, strict)
	if msg, ok := Problem(err); !ok || msg != "“farm.zip”: This file type is not allowed here. Allowed: png." {
		t.Errorf("import against file rules: %v (%q)", err, msg)
	}
	// Viewers cannot import.
	vera := dst.user("vera", store.RoleViewer, authz.Viewer)
	if _, err := dst.svc.ImportEntries(ctx, vera, path, target); !errors.Is(err, entries.ErrForbidden) {
		t.Errorf("viewer import: %v", err)
	}
}

func TestCategoryRoundTrip(t *testing.T) {
	src := newSource(t)
	x, err := src.svc.PrepareCategory(ctx, src.root, src.games)
	if err != nil {
		t.Fatal(err)
	}
	if x.Name != "games-category-flowshelf.zip" {
		t.Errorf("name = %q", x.Name)
	}
	m := x.Manifest
	if len(m.Categories) != 2 || m.Categories[0].Path != "" || m.Categories[1].Path != "factorio" ||
		len(m.Categories[0].Fields) != 6 || m.Categories[0].UploadLimit != 20<<20 || m.Categories[1].Roles[0] != store.RoleUploader {
		t.Fatalf("categories = %+v", m.Categories)
	}
	// Every entry is in, whoever owns it and whatever its state.
	if len(m.Entries) != 3 || m.Entries[1].Category != "factorio" || m.Entries[2].Visibility != "private" || m.Entries[1].Status != "draft" {
		t.Fatalf("entries = %+v", m.Entries)
	}
	first := write(t, x)

	dst := newInstance(t)
	admin := dst.user("ada", store.RoleAdmin, authz.Admin)
	report, err := dst.svc.ImportCategory(ctx, admin, first, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if report.Category == nil || report.Category.Path != "games" || len(report.Entries) != 3 || len(report.Notes) != 0 {
		t.Fatalf("report = %+v", report)
	}
	again, err := dst.svc.PrepareCategory(ctx, admin, report.Category.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := write(t, again)
	sameContent(t, "the categories", m.Categories, again.Manifest.Categories)
	sameContent(t, "the entries", m.Entries, again.Manifest.Entries)
	sameContent(t, "the archive members", members(t, first), members(t, second))

	// A second import next to the first gets a free address.
	report, err = dst.svc.ImportCategory(ctx, admin, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Category.Path != "games-2" || report.Category.Name != "Games (2)" {
		t.Errorf("second import = %+v", report.Category)
	}
	// Into a category, and without the role the subcategory was limited to.
	dst.exec(`UPDATE categories SET visibility = 'inherit' WHERE id IN (SELECT category_id FROM category_roles)`)
	dst.exec(`DELETE FROM category_roles`)
	dst.exec(`UPDATE users SET role = 'viewer' WHERE role = 'uploader'`)
	dst.exec(`DELETE FROM roles WHERE key = 'uploader'`)
	parent := dst.category(categories.Params{Name: "Archive", Visibility: store.CategoryInherit})
	report, err = dst.svc.ImportCategory(ctx, admin, first, &parent)
	if err != nil {
		t.Fatal(err)
	}
	if report.Category.Path != "archive/games" || len(report.Notes) != 1 || !strings.Contains(report.Notes[0], "visible to members now") {
		t.Errorf("import below a category: %+v", report)
	}
	if _, err := src.svc.PrepareCategory(ctx, src.ulli, src.games); !errors.Is(err, entries.ErrForbidden) {
		t.Errorf("uploader export: %v", err)
	}
	ulli := dst.user("ulli", store.RoleModerator, authz.Moderator)
	if _, err := dst.svc.ImportCategory(ctx, ulli, first, nil); !errors.Is(err, entries.ErrForbidden) {
		t.Errorf("moderator import: %v", err)
	}
}

func TestEntryExportRights(t *testing.T) {
	src := newSource(t)
	vera := src.user("vera", store.RoleViewer, authz.Viewer)
	// Downloads without an account are on for the farm.
	if _, err := src.svc.PrepareEntry(ctx, authz.Subject{}, src.farm); err != nil {
		t.Errorf("visitor export of an entry open to visitors: %v", err)
	}
	src.exec(`UPDATE entries SET anonymous_download = FALSE`)
	if _, err := src.svc.PrepareEntry(ctx, authz.Subject{}, src.farm); !errors.Is(err, entries.ErrSignInRequired) {
		t.Errorf("visitor export: %v", err)
	}
	if _, err := src.svc.PrepareEntry(ctx, vera, src.farm); err != nil {
		t.Errorf("member export: %v", err)
	}
	if _, err := src.svc.PrepareEntry(ctx, vera, src.secret); !errors.Is(err, entries.ErrNotFound) {
		t.Errorf("export of someone else's private entry: %v", err)
	}
}

func TestInstanceRoundTrip(t *testing.T) {
	src := newSource(t)
	// What must not travel: sessions, unfinished uploads.
	src.exec(`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at) VALUES ('h', 1, 1, 1, 9999999999)`)
	src.upload(src.ulli, src.games, "stray.zip", []byte("never attached"))
	mona := src.user("mona", store.RoleModerator, authz.Moderator)
	if _, err := src.inst.Prepare(ctx, mona); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("moderator export: %v", err)
	}
	snap, err := src.inst.Prepare(ctx, src.root)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if !strings.HasSuffix(snap.Name, "-instance-CONFIDENTIAL.zip") || !snap.Manifest.Confidential ||
		snap.Manifest.Counts["accounts"] != 3 || snap.Manifest.Counts["entries"] != 3 || snap.Manifest.Counts["files"] != 5 {
		t.Errorf("snapshot = %q %+v", snap.Name, snap.Manifest)
	}
	path := write(t, snap)
	got := members(t, path)
	if !strings.Contains(got["CONFIDENTIAL.txt"], "password hash") {
		t.Error("the export does not say it is confidential")
	}

	dst := newInstance(t)
	if _, err := dst.inst.Restore(ctx, path); err != nil {
		t.Fatalf("restore: %v", err)
	}
	for _, table := range restoredTables(t, src.conn) {
		if a, b := dump(t, src.conn, table), dump(t, dst.conn, table); a != b {
			t.Errorf("table %s differs:\nsource   %s\nrestored %s", table, a, b)
		}
	}
	var sessions, strays int
	dst.conn.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions)
	dst.conn.QueryRow(`SELECT COUNT(*) FROM uploads`).Scan(&strays)
	if sessions != 0 || strays != 0 {
		t.Errorf("restored %d sessions and %d uploads", sessions, strays)
	}
	// The restored instance works: search, files and an export of its own.
	root := authz.Subject{UserID: 1, RoleKey: store.RoleAdmin, Level: authz.Admin}
	x, err := dst.svc.PrepareCategory(ctx, root, src.games)
	if err != nil {
		t.Fatal(err)
	}
	original, err := src.svc.PrepareCategory(ctx, src.root, src.games)
	if err != nil {
		t.Fatal(err)
	}
	sameContent(t, "the content", original.Manifest.Entries, x.Manifest.Entries)
	sameContent(t, "the files", members(t, write(t, original)), members(t, write(t, x)))
	var found int
	if err := dst.conn.QueryRow(`SELECT COUNT(*) FROM entry_search WHERE entry_search MATCH 'iron'`).Scan(&found); err != nil || found != 1 {
		t.Errorf("search after restore found %d (%v)", found, err)
	}
	// A second restore is refused: the instance has accounts now.
	if _, err := dst.inst.Restore(ctx, path); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("restore over accounts: %v", err)
	}
}

// restoredTables are the tables a restore carries over.
func restoredTables(t *testing.T, conn *sql.DB) []string {
	t.Helper()
	c, err := conn.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tables, err := copiedTables(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tb := range tables {
		names = append(names, tb.name)
	}
	if len(names) < 30 {
		t.Fatalf("only %d tables: %v", len(names), names)
	}
	return names
}

// dump renders the rows of a table in a stable order. Uploads and content
// nothing refers to are not part of an export.
func dump(t *testing.T, conn *sql.DB, table string) string {
	t.Helper()
	query := `SELECT * FROM "` + table + `"`
	switch table {
	case "uploads":
		return ""
	case "blobs":
		query += ` WHERE refs > 0 AND hash NOT IN (SELECT blob_hash FROM uploads WHERE blob_hash IS NOT NULL)`
	case "entry_search":
		query = `SELECT rowid, * FROM entry_search`
	}
	rows, err := conn.Query(query)
	if err != nil {
		t.Fatalf("dump %s: %v", table, err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var lines []string
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprint(values...))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// archive builds a ZIP from members for the tests of broken exports.
func archive(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "made.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, body)
	}
	zw.Close()
	f.Close()
	return path
}

func manifestJSON(m Manifest) string {
	data, _ := json.Marshal(m)
	return string(data)
}

func TestBrokenExports(t *testing.T) {
	dst := newInstance(t)
	mia := dst.user("mia", store.RoleUploader, authz.Uploader)
	target := dst.category(categories.Params{Name: "Games", Visibility: store.CategoryInherit, TextContents: categories.TextsOn})
	notZip := filepath.Join(t.TempDir(), "x.zip")
	os.WriteFile(notZip, []byte("just text"), 0o600)
	entry := func(e Entry) string {
		return manifestJSON(Manifest{Format: Format, Version: 1, Kind: KindEntry, Entries: []Entry{e}})
	}
	file := File{Name: "a.zip", File: blobName(strings.Repeat("a", 64)), Size: 3, SHA256: strings.Repeat("a", 64)}
	cases := []struct {
		name, path, want string
	}{
		{"not a zip", notZip, ErrNotAnExport.Message},
		{"no manifest", archive(t, map[string]string{"readme.txt": "hi"}), ErrNotAnExport.Message},
		{"other json", archive(t, map[string]string{ManifestName: `{"format":"something"}`}), ErrNotAnExport.Message},
		{"newer format", archive(t, map[string]string{ManifestName: `{"format":"flowshelf-export","version":2,"kind":"entry"}`}),
			"This export was made by a newer FlowShelf (format 2). Update this instance first."},
		{"category here", archive(t, map[string]string{ManifestName: manifestJSON(Manifest{Format: Format, Version: 1, Kind: KindCategory})}),
			"This is the export of a category; it cannot be imported here."},
		{"missing file", archive(t, map[string]string{ManifestName: entry(Entry{Title: "A", Visibility: "public", Status: "draft", Versions: []Version{{Label: "v1", Files: []File{file}}}})}),
			"The export is damaged: files/" + strings.Repeat("a", 64) + " is missing."},
		{"wrong content", archive(t, map[string]string{
			ManifestName:                      entry(Entry{Title: "A", Visibility: "public", Status: "draft", Versions: []Version{{Label: "v1", Files: []File{file}}}}),
			blobName(strings.Repeat("a", 64)): "abc"}),
			"The export is damaged: files/" + strings.Repeat("a", 64) + " does not hold what its description says."},
		{"text too large", archive(t, map[string]string{ManifestName: entry(Entry{Title: "A", Visibility: "public", Status: "draft",
			Versions: []Version{{Label: "v1", Texts: []Text{{Format: "plain", File: textName("b"), Size: entries.TextMaxBytes + 1}}}}})}),
			"The export is damaged: texts/b.txt is too large for a text."},
		{"path outside", archive(t, map[string]string{"../evil": "x", ManifestName: entry(Entry{Title: "A", Visibility: "public", Status: "draft",
			Versions: []Version{{Label: "v1", Files: []File{{Name: "a", File: "../evil", Size: 1, SHA256: "x"}}}}})}),
			"The export is damaged: ../evil is missing."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := dst.svc.ImportEntries(ctx, mia, tc.path, target)
			msg, ok := Problem(err)
			if !ok || msg != tc.want {
				t.Errorf("err = %v\nwant %q", err, tc.want)
			}
		})
	}
	var left int
	if err := dst.conn.QueryRow(`SELECT COUNT(*) FROM uploads`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d uploads left behind", left)
	}
	// Instance exports: kind and schema are checked before anything happens.
	if _, err := dst.inst.Restore(ctx, archive(t, map[string]string{ManifestName: entry(Entry{Title: "A"})})); err == nil ||
		err.Error() != "This is the export of an entry; it cannot be imported here." {
		t.Errorf("entry as instance: %v", err)
	}
	// A database that would unpack to far more than it can hold is refused
	// before anything is written.
	bomb := filepath.Join(t.TempDir(), "bomb.zip")
	bf, _ := os.Create(bomb)
	zw := zip.NewWriter(bf)
	mw, _ := zw.Create(ManifestName)
	io.WriteString(mw, manifestJSON(Manifest{Format: Format, Version: 1, Kind: KindInstance, Schema: 1}))
	raw, _ := zw.CreateRaw(&zip.FileHeader{Name: DatabaseName, Method: zip.Deflate, CompressedSize64: 4, UncompressedSize64: 1 << 32})
	raw.Write([]byte{1, 2, 3, 4})
	zw.Close()
	bf.Close()
	if _, err := newInstance(t).inst.Restore(ctx, bomb); err == nil || err.Error() != "The export is damaged: its database is larger than it can be." {
		t.Errorf("database bomb: %v", err)
	}
	newer := manifestJSON(Manifest{Format: Format, Version: 1, Kind: KindInstance, Schema: 999})
	if _, err := dst.inst.Restore(ctx, archive(t, map[string]string{ManifestName: newer})); err == nil || !strings.Contains(err.Error(), "database version 999") {
		t.Errorf("newer schema: %v", err)
	}
}

func TestPlainVersionArchive(t *testing.T) {
	src := newSource(t)
	e, err := src.entries.Get(ctx, src.ulli, src.farm)
	if err != nil {
		t.Fatal(err)
	}
	var files []PlainFile
	for _, f := range e.Files {
		files = append(files, PlainFile{Name: f.Name, Hash: f.BlobHash})
	}
	files = append(files, PlainFile{Name: "readme.txt", Text: true, Body: "a text named like a file"}, PlainFile{Name: "../x/y.txt", Text: true, Body: "z"})
	var buf bytes.Buffer
	if err := WritePlain(ctx, &buf, src.files, time.Unix(1700000000, 0), files); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "readme.txt,farm-v2.zip,readme (2).txt,.._x_y.txt" {
		t.Errorf("names = %v", names)
	}
}
