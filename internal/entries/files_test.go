package entries

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	u := &uploader{f: f, files: files, svc: uploads.NewService(f.db, files, 1<<20)}
	f.svc.LimitFiles(u.svc.RulesIn)
	return u
}

// rules sets the upload rules of a category.
func (f *fixture) rules(category int64, limit, types string) {
	f.t.Helper()
	tree, err := f.cats.Tree(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	p := tree.ByID(category).Params()
	p.UploadLimit, p.UploadTypes = limit, types
	if err := f.cats.Update(ctx, category, p); err != nil {
		f.t.Fatalf("set rules: %v", err)
	}
}

func (f *fixture) quota(role string, bytes any) {
	f.t.Helper()
	if _, err := f.db.Exec(`UPDATE roles SET quota_bytes = ? WHERE key = ?`, bytes, role); err != nil {
		f.t.Fatal(err)
	}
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
	// The files are written directly, into a version as the service makes it.
	seeded, err := f.db.Exec(`INSERT INTO entry_versions (entry_id, label, created_at) VALUES (?, 'v1', 1)`, id)
	if err != nil {
		t.Fatal(err)
	}
	version, _ := seeded.LastInsertId()
	for i := range MaxFiles {
		hash := fmt.Sprintf("%064d", i) // digits only: a well-formed hash
		if _, err := f.db.Exec(`INSERT INTO blobs (hash, size, refs, created_at, unreferenced_since) VALUES (?, 1, 0, 1, 1)`, hash); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at)
			VALUES (?, ?, ?, ?, 1, 'application/octet-stream', ?, 1)`, id, version, hash, fmt.Sprintf("file-%d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	change := input(games, "Full")
	change.Uploads = []string{up.staged(f.ulli, "one-more.bin", "x")}
	err = f.svc.Update(ctx, f.ulli, id, change)
	if got := problems(t, err)["files"]; got != "A version can hold at most 100 files." {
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

// ---- Limits (category rules, quota) ----------------------------------------

func TestAttachedFilesMustFitTheCategoryLimit(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	small := f.category(games, "Small", store.CategoryInherit)
	f.rules(small, "10 B", "")

	// The uploads start without a category, so only the instance limit
	// was checked. The entry form decides.
	fits := up.staged(f.ulli, "fits.zip", "0123456789")
	big := up.staged(f.ulli, "big.zip", "0123456789X")

	in := input(small, "Too big")
	in.Uploads = []string{fits, big}
	_, err := f.svc.Create(ctx, f.ulli, in)
	if got := problems(t, err)["files"]; got != "big.zip is larger than the 10 B allowed per file in this category." {
		t.Errorf("message = %q", got)
	}
	if f.uploadCount() != 2 {
		t.Error("a rejected form used up the uploads")
	}

	// The same files are fine one level up, and the small one in both.
	in.CategoryID = games
	f.create(f.ulli, in)
	in = input(small, "Fits")
	in.Uploads = []string{up.staged(f.ulli, "fits.zip", "0123456789")}
	f.create(f.ulli, in)
}

func TestAttachedFilesMustHaveAnAllowedType(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	minecraft := f.category(0, "Minecraft", store.CategoryInherit)
	builds := f.category(minecraft, "Builds", store.CategoryInherit)
	other := f.category(0, "Other", store.CategoryInherit)
	f.rules(minecraft, "", "zip, schematic")

	exe := up.staged(f.ulli, "setup.exe", "MZ")
	plain := up.staged(f.ulli, "README", "read me")
	zip := up.staged(f.ulli, "World.ZIP", "PK")

	in := input(builds, "Wrong types")
	in.Uploads = []string{exe, zip, plain}
	_, err := f.svc.Create(ctx, f.ulli, in)
	want := "setup.exe has a file type that is not allowed in this category. Allowed: zip, schematic. " +
		"README has a file type that is not allowed in this category. Allowed: zip, schematic."
	if got := problems(t, err)["files"]; got != want {
		t.Errorf("message = %q", got)
	}

	in.Uploads = []string{zip}
	f.create(f.ulli, in)
	// Where no list applies, every type is fine.
	in = input(other, "Anything")
	in.Uploads = []string{exe, plain}
	f.create(f.ulli, in)
}

func TestInstanceFileTypesApplyToEntries(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	// Uploaded while everything was allowed, attached after the list came.
	exe := up.staged(f.ulli, "setup.exe", "MZ")
	if err := up.svc.SetInstanceTypes(ctx, f.admin, "zip"); err != nil {
		t.Fatal(err)
	}
	in := input(games, "Late")
	in.Uploads = []string{exe}
	_, err := f.svc.Create(ctx, f.ulli, in)
	if got := problems(t, err)["files"]; !strings.Contains(got, "setup.exe has a file type that is not allowed") {
		t.Errorf("message = %q", got)
	}
}

func TestMovingAnEntryChecksTheFilesItKeeps(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	strict := f.category(0, "Strict", store.CategoryInherit)
	f.rules(strict, "5 B", "txt")

	in := input(games, "Movable")
	in.Uploads = []string{up.staged(f.ulli, "big.txt", "0123456789"), up.staged(f.ulli, "ok.txt", "ok"), up.staged(f.ulli, "tool.exe", "MZ")}
	id := f.create(f.ulli, in)
	entry := f.get(f.ulli, id)

	// Saving without moving never complains about files that are there:
	// later rule changes do not lock an entry.
	f.rules(games, "1 B", "pdf")
	edit := input(games, "Movable")
	if err := f.svc.Update(ctx, f.ulli, id, edit); err != nil {
		t.Fatalf("save in place under stricter rules: %v", err)
	}

	move := input(strict, "Movable")
	err := f.svc.Update(ctx, f.ulli, id, move)
	want := "big.txt is larger than the 5 B allowed per file in this category. " +
		"tool.exe has a file type that is not allowed in this category. Allowed: txt."
	if got := problems(t, err)["files"]; got != want {
		t.Errorf("message = %q", got)
	}
	if got := f.get(f.ulli, id); got.CategoryID != games || len(got.Files) != 3 {
		t.Errorf("rejected move changed the entry: category %d, %d files", got.CategoryID, len(got.Files))
	}

	// Removing the files that do not fit lets the entry move.
	for _, file := range entry.Files {
		if file.Name != "ok.txt" {
			move.RemoveFiles = append(move.RemoveFiles, file.ID)
		}
	}
	if err := f.svc.Update(ctx, f.ulli, id, move); err != nil {
		t.Fatalf("move without the unfit files: %v", err)
	}
	if got := f.get(f.ulli, id); got.CategoryID != strict || fileNames(got) != "ok.txt" {
		t.Errorf("after the move: category %d, files %s", got.CategoryID, fileNames(got))
	}
}

func TestFilesOfEntriesCountForTheQuota(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	f.quota(store.RoleUploader, 20)

	in := input(games, "Twelve bytes")
	in.Uploads = []string{up.staged(f.ulli, "a.bin", "123456789012")}
	id := f.create(f.ulli, in)

	// Attaching did not change what ulli uses: 12 of 20 bytes.
	st, err := up.svc.Storage(ctx, f.ulli)
	if err != nil || st.Used != 12 || st.Left() != 8 {
		t.Fatalf("storage = %+v, %v", st, err)
	}
	if _, err := up.svc.Create(ctx, f.ulli, "b.bin", 9); !errors.Is(err, uploads.ErrQuotaExceeded) {
		t.Errorf("9 more bytes: %v", err)
	}
	// The same content in a second entry counts again: quota is about
	// what a member keeps, not about disk blocks.
	in = input(games, "Same again")
	in.Uploads = []string{up.staged(f.ulli, "a.bin", "12345678")}
	f.create(f.ulli, in)
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != 20 {
		t.Errorf("used = %d, want 20", st.Used)
	}

	// Removing a file or deleting the entry frees the room.
	if err := f.svc.Delete(ctx, f.ulli, id); err != nil {
		t.Fatal(err)
	}
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != 8 {
		t.Errorf("used after deleting = %d, want 8", st.Used)
	}
	up.staged(f.ulli, "c.bin", "123456789012")
}

func TestFilesAddedBySomeoneElseCountForTheOwner(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	f.quota(store.RoleUploader, 10)

	in := input(games, "Ulli's entry")
	in.Uploads = []string{up.staged(f.ulli, "a.bin", "123456")}
	id := f.create(f.ulli, in)

	// The moderator has no quota, but the entry is ulli's.
	edit := input(games, "Ulli's entry")
	edit.Uploads = []string{up.staged(f.mona, "extra.bin", "12345")}
	err := f.svc.Update(ctx, f.mona, id, edit)
	if got := problems(t, err)["files"]; got != "The owner of this entry does not have enough storage left for these files." {
		t.Errorf("message = %q", got)
	}
	if got := f.get(f.ulli, id); fileNames(got) != "a.bin" {
		t.Errorf("files after the rejected change: %s", fileNames(got))
	}

	edit.Uploads = []string{up.staged(f.mona, "small.bin", "1234")}
	if err := f.svc.Update(ctx, f.mona, id, edit); err != nil {
		t.Fatalf("a file that fits: %v", err)
	}
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != 10 {
		t.Errorf("owner uses %d, want 10", st.Used)
	}
	// What mona still holds are her two rejected or unused uploads.
	if st, _ := up.svc.Storage(ctx, f.mona); st.Used != 5 {
		t.Errorf("moderator uses %d, want 5", st.Used)
	}
}
