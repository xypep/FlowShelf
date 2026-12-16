package entries

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
)

// uploader gives a fixture the upload service, on its own data directory.
type uploader struct {
	f     *fixture
	files *storage.Store
	svc   *uploads.Service
}

func newUploader(f *fixture) *uploader {
	files := storage.New(f.t.TempDir(), f.db)
	return &uploader{f: f, files: files, svc: uploads.NewService(f.db, files, 1<<20)}
}

// staged uploads content completely and returns the upload ID.
func (u *uploader) staged(subject authz.Subject, name, content string) string {
	u.f.t.Helper()
	up, err := u.svc.Create(ctx, subject, name, int64(len(content)))
	if err != nil {
		u.f.t.Fatalf("create upload: %v", err)
	}
	if up, err = u.svc.Append(ctx, subject, up.ID, 0, strings.NewReader(content)); err != nil || !up.Complete {
		u.f.t.Fatalf("upload %q: %+v (%v)", name, up, err)
	}
	return up.ID
}

// unfinished starts an upload and sends only part of it.
func (u *uploader) unfinished(subject authz.Subject, name string) string {
	u.f.t.Helper()
	up, err := u.svc.Create(ctx, subject, name, 10)
	if err != nil {
		u.f.t.Fatal(err)
	}
	if _, err := u.svc.Append(ctx, subject, up.ID, 0, strings.NewReader("12345")); err != nil {
		u.f.t.Fatal(err)
	}
	return up.ID
}

func (u *uploader) refs(content string) int64 {
	u.f.t.Helper()
	sum := sha256.Sum256([]byte(content))
	blob, err := u.files.Stat(ctx, hex.EncodeToString(sum[:]))
	if err != nil {
		u.f.t.Fatalf("refs of %q: %v", content, err)
	}
	return blob.Refs
}

func fileNames(e Entry) string {
	names := make([]string, 0, len(e.Files))
	for _, file := range e.Files {
		names = append(names, file.Name)
	}
	return strings.Join(names, ",")
}

func (f *fixture) uploadCount() int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM uploads").Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestFilesAreAttachedFromFinishedUploads(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	in := input(games, "With files")
	in.Uploads = []string{up.staged(f.ulli, "map.zip", "zip-content"), up.staged(f.ulli, "readme.txt", "read me")}
	id := f.create(f.ulli, in)

	entry := f.get(f.ulli, id)
	if fileNames(entry) != "map.zip,readme.txt" {
		t.Fatalf("files = %q", fileNames(entry))
	}
	first := entry.Files[0]
	if first.Size != int64(len("zip-content")) || first.ContentType != "text/plain; charset=utf-8" || len(first.BlobHash) != 64 {
		t.Errorf("first file = %+v", first)
	}
	// The uploads are used up; the content is held by the files alone.
	if n := f.uploadCount(); n != 0 {
		t.Errorf("uploads left after attaching: %d", n)
	}
	if refs := up.refs("zip-content"); refs != 1 {
		t.Errorf("content refs = %d, want 1", refs)
	}

	// Editing: one more file, one removed. The same ID twice counts once.
	more := up.staged(f.ulli, "extra.bin", "extra-bytes!")
	change := input(games, "With files")
	change.Uploads = []string{more, more, ""}
	change.RemoveFiles = []int64{first.ID}
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	entry = f.get(f.ulli, id)
	if fileNames(entry) != "readme.txt,extra.bin" {
		t.Errorf("files after the change = %q", fileNames(entry))
	}
	if refs := up.refs("zip-content"); refs != 0 {
		t.Errorf("removed file still holds its content: refs = %d", refs)
	}
	// Saving again without naming files changes nothing.
	if err := f.svc.Update(ctx, f.ulli, id, input(games, "With files")); err != nil {
		t.Fatal(err)
	}
	if got := fileNames(f.get(f.ulli, id)); got != "readme.txt,extra.bin" {
		t.Errorf("files after an unrelated save = %q", got)
	}
}

func TestSameNameGetsANumber(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	in := input(games, "Twins")
	in.Uploads = []string{up.staged(f.ulli, "save.dat", "one"), up.staged(f.ulli, "save.dat", "two!"), up.staged(f.ulli, "SAVE.DAT", "three")}
	id := f.create(f.ulli, in)
	if got := fileNames(f.get(f.ulli, id)); got != "save.dat,save (2).dat,SAVE (3).DAT" {
		t.Errorf("files = %q", got)
	}
	again := input(games, "Twins")
	again.Uploads = []string{up.staged(f.ulli, "save.dat", "four"), up.staged(f.ulli, "noext", "a"), up.staged(f.ulli, "noext", "bb")}
	if err := f.svc.Update(ctx, f.ulli, id, again); err != nil {
		t.Fatal(err)
	}
	if got := fileNames(f.get(f.ulli, id)); got != "save.dat,save (2).dat,SAVE (3).DAT,save (4).dat,noext,noext (2)" {
		t.Errorf("files = %q", got)
	}
}

// Identical content in two entries is one stored file with two references.
func TestSameContentInTwoEntries(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	a := input(games, "A")
	a.Uploads = []string{up.staged(f.ulli, "shared.bin", "shared-content")}
	idA := f.create(f.ulli, a)
	b := input(games, "B")
	b.Uploads = []string{up.staged(f.olga, "copy.bin", "shared-content")}
	idB := f.create(f.olga, b)

	if refs := up.refs("shared-content"); refs != 2 {
		t.Fatalf("refs = %d, want 2", refs)
	}
	if err := f.svc.Delete(ctx, f.ulli, idA); err != nil {
		t.Fatal(err)
	}
	if refs := up.refs("shared-content"); refs != 1 {
		t.Errorf("refs after deleting one entry = %d, want 1", refs)
	}
	if got := fileNames(f.get(f.olga, idB)); got != "copy.bin" {
		t.Errorf("the other entry lost its file: %q", got)
	}
	if err := f.svc.Delete(ctx, f.olga, idB); err != nil {
		t.Fatal(err)
	}
	if refs := up.refs("shared-content"); refs != 0 {
		t.Errorf("refs after deleting both = %d, want 0", refs)
	}
}

func TestOnlyOwnFinishedUploadsCanBeAttached(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	const gone = "An uploaded file is no longer available. Add it again."

	cases := []struct {
		name   string
		upload string
		want   string
	}{
		{"someone else's upload", up.staged(f.olga, "theirs.bin", "theirs"), gone},
		{"unknown upload", strings.Repeat("a", 32), gone},
		{"malformed id", "../../etc/passwd", gone},
		{"unfinished upload", up.unfinished(f.ulli, "half.bin"), "A file has not finished uploading. Wait for it or remove it."},
	}
	for _, tc := range cases {
		in := input(games, "Sneaky")
		in.Uploads = []string{tc.upload}
		_, err := f.svc.Create(ctx, f.ulli, in)
		if got := problems(t, err)["files"]; got != tc.want {
			t.Errorf("%s: message = %q, want %q", tc.name, got, tc.want)
		}
	}
	var entries int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM entries").Scan(&entries); err != nil || entries != 0 {
		t.Errorf("entries created despite file problems: %d (%v)", entries, err)
	}
	// The foreign upload is still its owner's.
	if n := f.uploadCount(); n != 2 {
		t.Errorf("uploads = %d, want the two untouched ones", n)
	}

	// A moderator editing someone's entry attaches their own uploads, not the owner's.
	id := f.create(f.ulli, input(games, "Ulli's"))
	theirs := up.staged(f.ulli, "owner.bin", "owner-upload")
	change := input(games, "Ulli's")
	change.Uploads = []string{theirs}
	if err := f.svc.Update(ctx, f.mona, id, change); problems(t, err)["files"] != gone {
		t.Errorf("moderator attached the owner's upload: %v", err)
	}
	change.Uploads = []string{up.staged(f.mona, "fix.bin", "moderator-fix")}
	if err := f.svc.Update(ctx, f.mona, id, change); err != nil {
		t.Fatal(err)
	}
	if got := fileNames(f.get(f.ulli, id)); got != "fix.bin" {
		t.Errorf("files = %q", got)
	}
}

func TestFilesOfOtherEntriesCannotBeRemoved(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	theirs := input(games, "Olga's")
	theirs.Uploads = []string{up.staged(f.olga, "keep.bin", "keep-me")}
	theirID := f.create(f.olga, theirs)
	foreign := f.get(f.olga, theirID).Files[0].ID

	mine := input(games, "Ulli's")
	mine.Uploads = []string{up.staged(f.ulli, "mine.bin", "mine")}
	myID := f.create(f.ulli, mine)

	change := input(games, "Ulli's")
	change.RemoveFiles = []int64{foreign, 9999}
	if err := f.svc.Update(ctx, f.ulli, myID, change); err != nil {
		t.Fatal(err)
	}
	if got := fileNames(f.get(f.olga, theirID)); got != "keep.bin" {
		t.Errorf("a file of another entry was removed: %q", got)
	}
	if got := fileNames(f.get(f.ulli, myID)); got != "mine.bin" {
		t.Errorf("own files = %q", got)
	}
}

func TestFileCountIsLimited(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := f.create(f.ulli, input(games, "Full"))
	for i := range MaxFiles {
		hash := fmt.Sprintf("%064d", i) // digits only: a well-formed hash
		if _, err := f.db.Exec(`INSERT INTO blobs (hash, size, refs, created_at, unreferenced_since) VALUES (?, 1, 0, 1, 1)`, hash); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO entry_files (entry_id, blob_hash, name, size, content_type, position, created_at)
			VALUES (?, ?, ?, 1, 'application/octet-stream', ?, 1)`, id, hash, fmt.Sprintf("file-%d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	change := input(games, "Full")
	change.Uploads = []string{up.staged(f.ulli, "one-more.bin", "x")}
	err := f.svc.Update(ctx, f.ulli, id, change)
	if got := problems(t, err)["files"]; got != "An entry can hold at most 100 files." {
		t.Errorf("message = %q", got)
	}
	// Removing one in the same step makes room.
	change.RemoveFiles = []int64{f.get(f.ulli, id).Files[0].ID}
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatalf("swap one file: %v", err)
	}
	if got := len(f.get(f.ulli, id).Files); got != MaxFiles {
		t.Errorf("files = %d, want %d", got, MaxFiles)
	}
}

// A rejected form keeps the uploads: the member corrects the form and
// saves again without uploading anew.
func TestRejectedFormKeepsTheUploads(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	staged := up.staged(f.ulli, "patient.bin", "patient")

	in := input(games, "")
	in.Uploads = []string{staged}
	if _, err := f.svc.Create(ctx, f.ulli, in); problems(t, err)["title"] == "" {
		t.Fatalf("expected a title problem, got %v", err)
	}
	if n := f.uploadCount(); n != 1 {
		t.Fatalf("uploads after the rejected form = %d, want 1", n)
	}
	in.Title = "Now with a title"
	id := f.create(f.ulli, in)
	if got := fileNames(f.get(f.ulli, id)); got != "patient.bin" {
		t.Errorf("files = %q", got)
	}
}
