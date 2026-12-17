package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
)

var ctx = context.Background()

type fixture struct {
	t     *testing.T
	dir   string
	db    *sql.DB
	store *Store
	clock time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), db: testutil.NewDB(t), clock: time.Now()}
	f.store = New(f.dir, f.db)
	f.store.now = func() time.Time { return f.clock }
	return f
}

func hashOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func (f *fixture) put(content string) Blob {
	f.t.Helper()
	blob, err := f.store.Put(ctx, strings.NewReader(content))
	if err != nil {
		f.t.Fatalf("put: %v", err)
	}
	return blob
}

func (f *fixture) ref(hash string) {
	f.t.Helper()
	if err := Ref(ctx, store.New(f.db), hash); err != nil {
		f.t.Fatalf("ref: %v", err)
	}
}

func (f *fixture) unref(hash string) {
	f.t.Helper()
	if err := Unref(ctx, store.New(f.db), hash, f.clock); err != nil {
		f.t.Fatalf("unref: %v", err)
	}
}

func (f *fixture) cleanup() Report {
	f.t.Helper()
	report, err := f.store.Cleanup(ctx, Grace)
	if err != nil {
		f.t.Fatalf("cleanup: %v", err)
	}
	return report
}

func (f *fixture) refs(hash string) int64 {
	f.t.Helper()
	blob, err := f.store.Stat(ctx, hash)
	if err != nil {
		f.t.Fatalf("stat: %v", err)
	}
	return blob.Refs
}

// stored reports whether the content is on disk and known to the database.
func (f *fixture) stored(hash string) (onDisk, inDB bool) {
	f.t.Helper()
	_, err := os.Stat(f.store.path(hash))
	onDisk = err == nil
	_, err = f.store.Stat(ctx, hash)
	inDB = err == nil
	return onDisk, inDB
}

// files lists every regular file below a directory of the data dir.
func (f *fixture) files(sub string) []string {
	f.t.Helper()
	var names []string
	err := filepath.WalkDir(filepath.Join(f.dir, sub), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return names
}

// age makes a file look as if it was last written d ago.
func (f *fixture) age(path string, d time.Duration) {
	f.t.Helper()
	old := f.clock.Add(-d)
	if err := os.Chtimes(path, old, old); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(hash string) string {
	f.t.Helper()
	file, err := f.store.Open(hash)
	if err != nil {
		f.t.Fatalf("open: %v", err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func TestPutStoresByHash(t *testing.T) {
	f := newFixture(t)
	blob := f.put("hello archive")
	if blob.Hash != hashOf("hello archive") || blob.Size != 13 {
		t.Fatalf("blob = %+v", blob)
	}
	want := filepath.Join(f.dir, "blobs", blob.Hash[:2], blob.Hash)
	if got := f.store.path(blob.Hash); got != want {
		t.Errorf("path = %s, want %s", got, want)
	}
	if got := f.read(blob.Hash); got != "hello archive" {
		t.Errorf("content = %q", got)
	}
	row, err := f.store.Stat(ctx, blob.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if row.Size != 13 || row.Refs != 0 || row.UnreferencedSince == nil || *row.UnreferencedSince != f.clock.Unix() {
		t.Errorf("row = %+v", row)
	}
	if left := f.files("tmp"); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o007 != 0 {
		t.Errorf("content is accessible to everyone: %v", info.Mode().Perm())
	}

	// The empty file is content like any other.
	empty := f.put("")
	if empty.Hash != hashOf("") || empty.Size != 0 || f.read(empty.Hash) != "" {
		t.Errorf("empty content = %+v", empty)
	}
}

func TestIdenticalContentIsStoredOnce(t *testing.T) {
	f := newFixture(t)
	first := f.put("same bytes")
	path := f.store.path(first.Hash)
	f.age(path, time.Hour) // a rewrite would reset the modification time
	before, _ := os.Stat(path)

	second := f.put("same bytes")
	third, err := f.store.Put(ctx, bytes.NewReader([]byte("same bytes")))
	if err != nil {
		t.Fatal(err)
	}
	if second != first || third != first {
		t.Fatalf("identities differ: %+v %+v %+v", first, second, third)
	}
	if files := f.files("blobs"); len(files) != 1 {
		t.Errorf("files in the store = %v, want one", files)
	}
	after, _ := os.Stat(path)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("the stored file was written again")
	}
	totals, err := f.store.Totals(ctx)
	if err != nil || totals.Blobs != 1 || totals.Bytes != int64(len("same bytes")) {
		t.Errorf("totals = %+v (%v)", totals, err)
	}
	if left := f.files("tmp"); len(left) != 0 {
		t.Errorf("temporary files of duplicates left behind: %v", left)
	}

	other := f.put("other bytes")
	if other.Hash == first.Hash {
		t.Fatal("different content, same hash")
	}
	if files := f.files("blobs"); len(files) != 2 {
		t.Errorf("files in the store = %v, want two", files)
	}
}

func TestConcurrentPutsOfTheSameContent(t *testing.T) {
	f := newFixture(t)
	content := strings.Repeat("parallel upload ", 5000)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			blob, err := f.store.Put(ctx, strings.NewReader(content))
			if err == nil && blob.Hash != hashOf(content) {
				err = fmt.Errorf("hash = %s", blob.Hash)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if files := f.files("blobs"); len(files) != 1 {
		t.Errorf("files in the store = %d, want one", len(files))
	}
	if left := f.files("tmp"); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
	if got := f.read(hashOf(content)); got != content {
		t.Error("stored content is damaged")
	}
}

func TestReferenceCounting(t *testing.T) {
	f := newFixture(t)
	blob := f.put("counted")
	f.ref(blob.Hash)
	f.ref(blob.Hash)
	row, _ := f.store.Stat(ctx, blob.Hash)
	if row.Refs != 2 || row.UnreferencedSince != nil {
		t.Fatalf("after two refs: %+v", row)
	}

	f.clock = f.clock.Add(time.Hour)
	f.unref(blob.Hash)
	row, _ = f.store.Stat(ctx, blob.Hash)
	if row.Refs != 1 || row.UnreferencedSince != nil {
		t.Fatalf("after one unref: %+v", row)
	}
	f.unref(blob.Hash)
	row, _ = f.store.Stat(ctx, blob.Hash)
	if row.Refs != 0 || row.UnreferencedSince == nil || *row.UnreferencedSince != f.clock.Unix() {
		t.Fatalf("after the last unref: %+v", row)
	}

	q := store.New(f.db)
	if err := Unref(ctx, q, blob.Hash, f.clock); !errors.Is(err, ErrNotReferenced) {
		t.Errorf("unref without a reference = %v, want ErrNotReferenced", err)
	}
	if got := f.refs(blob.Hash); got != 0 {
		t.Errorf("refs went below zero: %d", got)
	}
	unknown := hashOf("never stored")
	if err := Ref(ctx, q, unknown); !errors.Is(err, ErrNotFound) {
		t.Errorf("ref of unknown content = %v, want ErrNotFound", err)
	}
	if err := Unref(ctx, q, unknown, f.clock); !errors.Is(err, ErrNotFound) {
		t.Errorf("unref of unknown content = %v, want ErrNotFound", err)
	}
}

// A reference taken in a transaction that fails must not stay.
func TestReferencesFollowTheTransaction(t *testing.T) {
	f := newFixture(t)
	blob := f.put("transactional")
	boom := errors.New("boom")
	err := db.InTx(ctx, f.db, func(tx *sql.Tx) error {
		if err := Ref(ctx, store.New(f.db).WithTx(tx), blob.Hash); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if got := f.refs(blob.Hash); got != 0 {
		t.Errorf("refs after a rolled back transaction = %d, want 0", got)
	}
	err = db.InTx(ctx, f.db, func(tx *sql.Tx) error {
		return Ref(ctx, store.New(f.db).WithTx(tx), blob.Hash)
	})
	if err != nil || f.refs(blob.Hash) != 1 {
		t.Errorf("refs after a committed transaction = %d (%v), want 1", f.refs(blob.Hash), err)
	}
}

func TestCleanupRemovesUnreferencedContentAfterTheGracePeriod(t *testing.T) {
	f := newFixture(t)
	kept := f.put("still referenced")
	f.ref(kept.Hash)
	dropped := f.put("once referenced")
	f.ref(dropped.Hash)
	never := f.put("never referenced")

	f.clock = f.clock.Add(time.Hour)
	f.unref(dropped.Hash)

	// Inside the grace period nothing goes.
	f.clock = f.clock.Add(Grace - 2*time.Hour)
	if report := f.cleanup(); report.Any() {
		t.Fatalf("cleanup inside the grace period removed something: %+v", report)
	}

	// "never" was stored an hour before "dropped" lost its reference.
	f.clock = f.clock.Add(90 * time.Minute)
	report := f.cleanup()
	if report.Blobs != 1 || report.Bytes != never.Size {
		t.Errorf("first cleanup = %+v, want the never referenced content", report)
	}
	if onDisk, inDB := f.stored(never.Hash); onDisk || inDB {
		t.Errorf("never referenced content: on disk %v, in database %v", onDisk, inDB)
	}
	if onDisk, inDB := f.stored(dropped.Hash); !onDisk || !inDB {
		t.Error("content was removed before its own grace period ended")
	}

	f.clock = f.clock.Add(time.Hour)
	report = f.cleanup()
	if report.Blobs != 1 || report.Bytes != dropped.Size {
		t.Errorf("second cleanup = %+v, want the dropped content", report)
	}
	if onDisk, inDB := f.stored(dropped.Hash); onDisk || inDB {
		t.Errorf("dropped content: on disk %v, in database %v", onDisk, inDB)
	}

	// Referenced content stays, however old.
	f.clock = f.clock.Add(1000 * time.Hour)
	if report := f.cleanup(); report.Blobs != 0 {
		t.Errorf("cleanup removed referenced content: %+v", report)
	}
	if got := f.read(kept.Hash); got != "still referenced" {
		t.Errorf("referenced content = %q", got)
	}
	if _, err := f.store.Open(dropped.Hash); !errors.Is(err, ErrNotFound) {
		t.Errorf("open removed content = %v, want ErrNotFound", err)
	}
	// Empty directories are no problem and a second run finds nothing.
	if report := f.cleanup(); report.Any() {
		t.Errorf("repeated cleanup = %+v", report)
	}
}

// Deduplication and cleanup together: content shared by two owners goes
// only when both let go, and delivering it again saves it.
func TestSharedContentSurvivesUntilTheLastReference(t *testing.T) {
	f := newFixture(t)
	a := f.put("shared")
	f.ref(a.Hash)
	b := f.put("shared")
	f.ref(b.Hash)
	if a != b || f.refs(a.Hash) != 2 {
		t.Fatalf("refs = %d, want 2 for one content", f.refs(a.Hash))
	}

	f.unref(a.Hash)
	f.clock = f.clock.Add(Grace + time.Hour)
	if report := f.cleanup(); report.Blobs != 0 {
		t.Fatalf("content with one reference left was removed: %+v", report)
	}

	f.unref(a.Hash)
	f.clock = f.clock.Add(Grace - time.Hour)
	// Uploaded again just before the grace period ends: the clock restarts,
	// so the new upload has time to be attached.
	again := f.put("shared")
	f.clock = f.clock.Add(2 * time.Hour)
	if report := f.cleanup(); report.Blobs != 0 {
		t.Fatalf("content delivered again was removed: %+v", report)
	}
	f.ref(again.Hash)
	f.clock = f.clock.Add(100 * Grace)
	if report := f.cleanup(); report.Blobs != 0 || f.read(again.Hash) != "shared" {
		t.Fatalf("referenced content was removed: %+v", report)
	}
}

func TestCleanupRemovesStrayAndTemporaryFiles(t *testing.T) {
	f := newFixture(t)
	known := f.put("known")
	f.ref(known.Hash)

	// A file a crash left in the store: looks like content, has no row.
	strayHash := hashOf("stray")
	stray := f.store.path(strayHash)
	if err := os.MkdirAll(filepath.Dir(stray), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stray, []byte("stray"), 0o640); err != nil {
		t.Fatal(err)
	}
	// Something that does not belong there at all.
	junk := filepath.Join(f.dir, "blobs", known.Hash[:2], "notes.txt")
	if err := os.WriteFile(junk, []byte("?"), 0o640); err != nil {
		t.Fatal(err)
	}
	// Content filed under the wrong directory is not what its name claims.
	misplaced := filepath.Join(f.dir, "blobs", "zz", known.Hash)
	if err := os.MkdirAll(filepath.Dir(misplaced), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(misplaced, []byte("known"), 0o640); err != nil {
		t.Fatal(err)
	}
	tmpDir, err := f.store.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	abandoned := filepath.Join(tmpDir, "put-abandoned")
	active := filepath.Join(tmpDir, "put-active")
	for _, path := range []string{abandoned, active} {
		if err := os.WriteFile(path, []byte("partial"), 0o640); err != nil {
			t.Fatal(err)
		}
	}

	// Fresh files are left alone: they may belong to an upload in progress.
	if report := f.cleanup(); report.Any() {
		t.Fatalf("cleanup touched fresh files: %+v", report)
	}

	for _, path := range []string{stray, junk, misplaced, abandoned, f.store.path(known.Hash)} {
		f.age(path, Grace+time.Hour)
	}
	report := f.cleanup()
	if report.Strays != 3 || report.Temp != 1 || report.Blobs != 0 {
		t.Errorf("cleanup = %+v, want 3 strays and 1 temporary file", report)
	}
	for _, gone := range []string{stray, junk, misplaced, abandoned} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there", gone)
		}
	}
	if _, err := os.Stat(active); err != nil {
		t.Error("a temporary file in use was removed")
	}
	if got := f.read(known.Hash); got != "known" {
		t.Errorf("known content was touched: %q", got)
	}
}

func TestCleanupWithoutAnythingStored(t *testing.T) {
	f := newFixture(t)
	if report := f.cleanup(); report.Any() {
		t.Errorf("cleanup of an empty store = %+v", report)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "blobs")); !os.IsNotExist(err) {
		t.Error("cleanup created directories")
	}
}

func TestCleanupWorksThroughMoreThanOneBatch(t *testing.T) {
	f := newFixture(t)
	const count = cleanupBatch + 40
	for i := range count {
		f.put(fmt.Sprintf("content %d", i))
	}
	keep := f.put("keep")
	f.ref(keep.Hash)
	f.clock = f.clock.Add(Grace + time.Minute)
	report := f.cleanup()
	if report.Blobs != count {
		t.Errorf("removed %d, want %d", report.Blobs, count)
	}
	if files := f.files("blobs"); len(files) != 1 {
		t.Errorf("files left = %d, want 1", len(files))
	}
}

func TestPutRepairsAMissingFile(t *testing.T) {
	f := newFixture(t)
	blob := f.put("precious")
	f.ref(blob.Hash)
	if err := os.Remove(f.store.path(blob.Hash)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Open(blob.Hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open = %v", err)
	}
	f.put("precious")
	if got := f.read(blob.Hash); got != "precious" {
		t.Errorf("content after delivering it again = %q", got)
	}
	if got := f.refs(blob.Hash); got != 1 {
		t.Errorf("refs = %d, want the existing reference kept", got)
	}
}

func TestImportTakesAFinishedFile(t *testing.T) {
	f := newFixture(t)
	tmpDir, err := f.store.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) string {
		path := filepath.Join(tmpDir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	first := write("upload-1", "assembled upload")
	blob, err := f.store.Import(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if blob.Hash != hashOf("assembled upload") || blob.Size != 16 || f.read(blob.Hash) != "assembled upload" {
		t.Errorf("imported = %+v", blob)
	}
	// The same content once more: a duplicate, and its file is gone too.
	second := write("upload-2", "assembled upload")
	again, err := f.store.Import(ctx, second)
	if err != nil || again != blob {
		t.Errorf("duplicate import = %+v (%v)", again, err)
	}
	if left := f.files("tmp"); len(left) != 0 {
		t.Errorf("files left in tmp: %v", left)
	}
	if files := f.files("blobs"); len(files) != 1 {
		t.Errorf("files in the store = %v", files)
	}

	// Only files of the temporary directory are taken.
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, filepath.Join(tmpDir, "..", "flowshelf.db"), filepath.Join(tmpDir, "sub", "file")} {
		if _, err := f.store.Import(ctx, path); !errors.Is(err, ErrOutsideTemp) {
			t.Errorf("import %s = %v, want ErrOutsideTemp", path, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("a file outside the temporary directory was touched")
	}
	if _, err := f.store.Import(ctx, filepath.Join(tmpDir, "missing")); err == nil {
		t.Error("importing a missing file succeeded")
	}
}

func TestAdoptTrustsTheHashButChecksTheSize(t *testing.T) {
	f := newFixture(t)
	tmpDir, err := f.store.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) string {
		path := filepath.Join(tmpDir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	want := Blob{Hash: hashOf("hashed while written"), Size: 20}
	if err := f.store.Adopt(ctx, write("upload-1", "hashed while written"), want); err != nil {
		t.Fatal(err)
	}
	if got := f.read(want.Hash); got != "hashed while written" {
		t.Errorf("content = %q", got)
	}
	// A duplicate is dropped, its temporary file too.
	if err := f.store.Adopt(ctx, write("upload-2", "hashed while written"), want); err != nil {
		t.Fatal(err)
	}
	if files := f.files("blobs"); len(files) != 1 {
		t.Errorf("files in the store = %v", files)
	}
	if left := f.files("tmp"); len(left) != 0 {
		t.Errorf("files left in tmp: %v", left)
	}

	short := write("upload-3", "cut off")
	if err := f.store.Adopt(ctx, short, Blob{Hash: hashOf("something longer"), Size: 16}); err == nil {
		t.Error("a file of the wrong size was adopted")
	}
	if err := f.store.Adopt(ctx, short, Blob{Hash: "not-a-hash", Size: 7}); err == nil {
		t.Error("an invalid hash was accepted")
	}
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Adopt(ctx, outside, Blob{Hash: hashOf("x"), Size: 1}); !errors.Is(err, ErrOutsideTemp) {
		t.Errorf("adopt from outside = %v, want ErrOutsideTemp", err)
	}
	if files := f.files("blobs"); len(files) != 1 {
		t.Errorf("a refused file reached the store: %v", files)
	}
}

func TestOpenRejectsAnythingButAHash(t *testing.T) {
	f := newFixture(t)
	f.put("x")
	for _, name := range []string{"", "abc", "../../flowshelf.db", strings.Repeat("g", 64), strings.Repeat("A", 64),
		strings.Repeat("a", 63) + "/", "../" + strings.Repeat("a", 61), strings.Repeat("a", 65)} {
		if ValidHash(name) {
			t.Errorf("ValidHash(%q) = true", name)
		}
		if _, err := f.store.Open(name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Open(%q) = %v, want ErrNotFound", name, err)
		}
	}
	if !ValidHash(hashOf("x")) {
		t.Error("a real hash is not valid")
	}
}

// failingReader breaks off after some bytes, like a dropped connection.
type failingReader struct{ left int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, errors.New("connection lost")
	}
	n := min(len(p), r.left)
	r.left -= n
	return n, nil
}

func TestBrokenPutLeavesNothingBehind(t *testing.T) {
	f := newFixture(t)
	if _, err := f.store.Put(ctx, &failingReader{left: 1 << 20}); err == nil {
		t.Fatal("put from a failing reader succeeded")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.store.Put(cancelled, strings.NewReader("never read")); !errors.Is(err, context.Canceled) {
		t.Errorf("put with a cancelled context = %v", err)
	}
	if left := append(f.files("tmp"), f.files("blobs")...); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
	totals, err := f.store.Totals(ctx)
	if err != nil || totals.Blobs != 0 {
		t.Errorf("totals = %+v (%v)", totals, err)
	}
}

// Large content is streamed: memory stays flat while the hash is right.
func TestPutStreamsLargeContent(t *testing.T) {
	f := newFixture(t)
	const size = 64 << 20
	source := io.LimitReader(rand.New(rand.NewSource(1)), size)
	hasher := sha256.New()

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	blob, err := f.store.Put(ctx, io.TeeReader(source, hasher))
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)

	if blob.Size != size || blob.Hash != hex.EncodeToString(hasher.Sum(nil)) {
		t.Errorf("blob = %+v", blob)
	}
	if grown := int64(after.TotalAlloc - before.TotalAlloc); grown > 8<<20 {
		t.Errorf("storing %d MB allocated %d MB, want a small constant", size>>20, grown>>20)
	}
	info, err := os.Stat(f.store.path(blob.Hash))
	if err != nil || info.Size() != size {
		t.Errorf("stored file: %v, %v", info, err)
	}
}

// Content a kept backup needs stays, without a reference and without a
// row: restoring the backup brings back the rows that point to it.
func TestCleanupKeepsWhatABackupNeeds(t *testing.T) {
	f := newFixture(t)
	needed := f.put("needed by a backup")
	f.ref(needed.Hash)
	other := f.put("not needed")
	f.ref(other.Hash)
	if _, err := f.db.Exec(`INSERT INTO backup_files (hash) VALUES (?)`, needed.Hash); err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(time.Hour)
	f.unref(needed.Hash)
	f.unref(other.Hash)

	// A file the backup needs but no row describes (as after a restore of
	// an older backup) is no stray either.
	strayHash := hashOf("only in a backup")
	stray := f.store.path(strayHash)
	if err := os.MkdirAll(filepath.Dir(stray), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stray, []byte("only in a backup"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO backup_files (hash) VALUES (?)`, strayHash); err != nil {
		t.Fatal(err)
	}
	f.age(stray, Grace+time.Hour)

	f.clock = f.clock.Add(Grace + time.Hour)
	report := f.cleanup()
	if report.Blobs != 1 || report.Bytes != other.Size || report.Strays != 0 {
		t.Errorf("cleanup = %+v, want only the content no backup needs", report)
	}
	if onDisk, inDB := f.stored(needed.Hash); !onDisk || !inDB {
		t.Errorf("content a backup needs: on disk %v, in database %v", onDisk, inDB)
	}
	if _, err := os.Stat(stray); err != nil {
		t.Error("a file a backup needs was removed as a stray")
	}
	// Once no backup needs it any more, it goes.
	if _, err := f.db.Exec(`DELETE FROM backup_files`); err != nil {
		t.Fatal(err)
	}
	if report := f.cleanup(); report.Blobs != 1 || report.Strays != 1 {
		t.Errorf("cleanup after the backups went = %+v, want the content and the stray", report)
	}
}
