package uploads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/testutil"
)

var ctx = context.Background()

type fixture struct {
	t     *testing.T
	dir   string
	db    *sql.DB
	files *storage.Store
	svc   *Service
	clock time.Time

	anon, viewer, ulli, olga, mona, admin authz.Subject
}

const testMaxBytes = 1 << 30

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), db: testutil.NewDB(t), clock: time.Now()}
	f.files = storage.New(f.dir, f.db)
	f.svc = f.service()
	f.viewer = f.user("vera", store.RoleViewer, authz.Viewer)
	f.ulli = f.user("ulli", store.RoleUploader, authz.Uploader)
	f.olga = f.user("olga", store.RoleUploader, authz.Uploader)
	f.mona = f.user("mona", store.RoleModerator, authz.Moderator)
	f.admin = f.user("root", store.RoleAdmin, authz.Admin)
	return f
}

// service returns a fresh Service on the same data, like after a restart.
func (f *fixture) service() *Service {
	svc := NewService(f.db, f.files, testMaxBytes)
	svc.now = func() time.Time { return f.clock }
	return svc
}

func (f *fixture) user(name, role string, level authz.Level) authz.Subject {
	f.t.Helper()
	res, err := f.db.Exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at)
		VALUES (?, 'x', 'active', ?, 1, 1)`, name, role)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return authz.Subject{UserID: id, RoleKey: role, Level: level}
}

func (f *fixture) create(subject authz.Subject, name string, size int64) Upload {
	f.t.Helper()
	u, err := f.svc.Create(ctx, subject, name, size)
	if err != nil {
		f.t.Fatalf("create upload: %v", err)
	}
	return u
}

func (f *fixture) append(subject authz.Subject, id string, offset int64, data string) Upload {
	f.t.Helper()
	u, err := f.svc.Append(ctx, subject, id, offset, strings.NewReader(data))
	if err != nil {
		f.t.Fatalf("append at %d: %v", offset, err)
	}
	return u
}

func (f *fixture) content(hash string) string {
	f.t.Helper()
	file, err := f.files.Open(hash)
	if err != nil {
		f.t.Fatalf("open content: %v", err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func (f *fixture) tempFiles() []string {
	f.t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.dir, "tmp"))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func hashOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func TestUploadInPieces(t *testing.T) {
	f := newFixture(t)
	const content = "The quick brown fox jumps over the lazy dog."
	u := f.create(f.ulli, "fox.txt", int64(len(content)))
	if !ValidID(u.ID) || u.Received != 0 || u.Complete || u.Filename != "fox.txt" || u.Size != int64(len(content)) {
		t.Fatalf("new upload = %+v", u)
	}
	if !u.Expires.Equal(time.Unix(f.clock.Unix(), 0).Add(IdleTimeout)) {
		t.Errorf("expires = %v", u.Expires)
	}

	u = f.append(f.ulli, u.ID, 0, content[:10])
	if u.Received != 10 || u.Complete {
		t.Fatalf("after the first piece = %+v", u)
	}
	u = f.append(f.ulli, u.ID, 10, content[10:30])
	if u.Received != 30 || u.Complete {
		t.Fatalf("after the second piece = %+v", u)
	}
	// A piece without data changes nothing.
	if u = f.append(f.ulli, u.ID, 30, ""); u.Received != 30 || u.Complete {
		t.Fatalf("after an empty piece = %+v", u)
	}
	u = f.append(f.ulli, u.ID, 30, content[30:])
	if !u.Complete || u.Received != u.Size || u.BlobHash != hashOf(content) {
		t.Fatalf("after the last piece = %+v", u)
	}
	if u.ContentType != "text/plain; charset=utf-8" {
		t.Errorf("content type = %q", u.ContentType)
	}
	if got := f.content(u.BlobHash); got != content {
		t.Errorf("stored content = %q", got)
	}
	if left := f.tempFiles(); len(left) != 0 {
		t.Errorf("partial files left: %v", left)
	}
	// The staged upload holds the content.
	blob, err := f.files.Stat(ctx, u.BlobHash)
	if err != nil || blob.Refs != 1 {
		t.Errorf("content refs = %+v (%v), want 1", blob, err)
	}
	// Asking again or sending "nothing more" is fine; more data is not.
	if again := f.append(f.ulli, u.ID, u.Size, ""); !again.Complete {
		t.Errorf("empty piece after completion = %+v", again)
	}
	if _, err := f.svc.Append(ctx, f.ulli, u.ID, u.Size, strings.NewReader("x")); !errors.Is(err, ErrTooMuchData) {
		t.Errorf("data after completion = %v, want ErrTooMuchData", err)
	}
}

func TestEmptyFileIsCompleteAtOnce(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "empty.txt", 0)
	if !u.Complete || u.BlobHash != hashOf("") {
		t.Fatalf("empty upload = %+v", u)
	}
	if got := f.content(u.BlobHash); got != "" {
		t.Errorf("content = %q", got)
	}
}

func TestOffsetMustContinueWhereTheUploadStopped(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "a.bin", 10)
	f.append(f.ulli, u.ID, 0, "12345")
	for _, offset := range []int64{0, 4, 6, 10, -1} {
		if _, err := f.svc.Append(ctx, f.ulli, u.ID, offset, strings.NewReader("x")); !errors.Is(err, ErrOffsetMismatch) {
			t.Errorf("append at %d = %v, want ErrOffsetMismatch", offset, err)
		}
	}
	if got, _ := f.svc.Get(ctx, f.ulli, u.ID); got.Received != 5 {
		t.Errorf("received after refused pieces = %d, want 5", got.Received)
	}
	// More than declared is refused and what fits is not half-kept.
	if _, err := f.svc.Append(ctx, f.ulli, u.ID, 5, strings.NewReader("678901")); !errors.Is(err, ErrTooMuchData) {
		t.Errorf("too much data = %v, want ErrTooMuchData", err)
	}
	if got, _ := f.svc.Get(ctx, f.ulli, u.ID); got.Received != 5 || got.Complete {
		t.Errorf("after too much data = %+v", got)
	}
	done := f.append(f.ulli, u.ID, 5, "67890")
	if !done.Complete || done.BlobHash != hashOf("1234567890") {
		t.Errorf("finished = %+v", done)
	}
}

func TestWhoMayUpload(t *testing.T) {
	f := newFixture(t)
	for name, subject := range map[string]authz.Subject{"visitor": f.anon, "viewer": f.viewer} {
		if _, err := f.svc.Create(ctx, subject, "x", 1); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s creates an upload: %v, want ErrForbidden", name, err)
		}
	}
	for name, subject := range map[string]authz.Subject{"uploader": f.ulli, "moderator": f.mona, "admin": f.admin} {
		if _, err := f.svc.Create(ctx, subject, "x", 1); err != nil {
			t.Errorf("%s cannot create an upload: %v", name, err)
		}
	}
}

// An upload belongs to whoever started it. Nobody else can look at it,
// add to it or cancel it, not even staff.
func TestUploadsArePrivateToTheirOwner(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "mine.bin", 4)
	f.append(f.ulli, u.ID, 0, "12")
	for name, other := range map[string]authz.Subject{"visitor": f.anon, "viewer": f.viewer, "other uploader": f.olga, "moderator": f.mona, "admin": f.admin} {
		if _, err := f.svc.Get(ctx, other, u.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s reads the upload: %v", name, err)
		}
		if _, err := f.svc.Append(ctx, other, u.ID, 2, strings.NewReader("34")); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s writes to the upload: %v", name, err)
		}
		if err := f.svc.Cancel(ctx, other, u.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s cancels the upload: %v", name, err)
		}
	}
	if got, err := f.svc.Get(ctx, f.ulli, u.ID); err != nil || got.Received != 2 {
		t.Errorf("upload after foreign attempts = %+v (%v)", got, err)
	}
	// An owner who lost the right to upload cannot continue either.
	demoted := f.ulli
	demoted.RoleKey, demoted.Level = store.RoleViewer, authz.Viewer
	if _, err := f.svc.Append(ctx, demoted, u.ID, 2, strings.NewReader("34")); !errors.Is(err, ErrNotFound) {
		t.Errorf("demoted owner writes: %v", err)
	}
	for _, id := range []string{"", "nope", strings.Repeat("z", 32), "../" + strings.Repeat("a", 29), strings.Repeat("a", 32)} {
		if _, err := f.svc.Get(ctx, f.ulli, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

func TestSizeLimits(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Create(ctx, f.ulli, "big", testMaxBytes+1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the limit = %v, want ErrTooLarge", err)
	}
	if _, err := f.svc.Create(ctx, f.ulli, "exact", testMaxBytes); err != nil {
		t.Errorf("exactly the limit = %v", err)
	}
	if _, err := f.svc.Create(ctx, f.ulli, "negative", -1); !errors.Is(err, ErrInvalidSize) {
		t.Errorf("negative size = %v, want ErrInvalidSize", err)
	}
}

func TestOpenUploadsAreCapped(t *testing.T) {
	f := newFixture(t)
	for range MaxOpen - 1 {
		f.create(f.ulli, "x", 1)
	}
	last := f.create(f.ulli, "x", 1)
	if _, err := f.svc.Create(ctx, f.ulli, "one too many", 1); !errors.Is(err, ErrTooManyOpen) {
		t.Fatalf("upload %d = %v, want ErrTooManyOpen", MaxOpen+1, err)
	}
	// Someone else is not affected, and cancelling makes room.
	f.create(f.olga, "x", 1)
	if err := f.svc.Cancel(ctx, f.ulli, last.ID); err != nil {
		t.Fatal(err)
	}
	f.create(f.ulli, "fits again", 1)
}

func TestCancelRemovesEverything(t *testing.T) {
	f := newFixture(t)
	open := f.create(f.ulli, "open.bin", 10)
	f.append(f.ulli, open.ID, 0, "12345")
	if len(f.tempFiles()) != 1 {
		t.Fatalf("partial files = %v, want one", f.tempFiles())
	}
	if err := f.svc.Cancel(ctx, f.ulli, open.ID); err != nil {
		t.Fatal(err)
	}
	if left := f.tempFiles(); len(left) != 0 {
		t.Errorf("partial file left after cancelling: %v", left)
	}
	if _, err := f.svc.Get(ctx, f.ulli, open.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancelled upload = %v", err)
	}
	if err := f.svc.Cancel(ctx, f.ulli, open.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancelling twice = %v", err)
	}

	// A finished upload that is cancelled lets go of its content.
	done := f.create(f.ulli, "done.bin", 3)
	done = f.append(f.ulli, done.ID, 0, "abc")
	if err := f.svc.Cancel(ctx, f.ulli, done.ID); err != nil {
		t.Fatal(err)
	}
	blob, err := f.files.Stat(ctx, done.BlobHash)
	if err != nil || blob.Refs != 0 || blob.UnreferencedSince == nil {
		t.Errorf("content after cancelling = %+v (%v), want no reference", blob, err)
	}
}

// A browser cancels a running upload by dropping the connection and asking
// for the removal at once: Cancel waits for the writer to notice instead
// of refusing.
func TestCancelWaitsForAnInterruptedWrite(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "cancelled.bin", 6)
	reader, writer := io.Pipe()
	result := make(chan error, 1)
	go func() {
		_, err := f.svc.Append(ctx, f.ulli, u.ID, 0, reader)
		result <- err
	}()
	if _, err := writer.Write([]byte("abc")); err != nil { // the upload is being written
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		writer.CloseWithError(io.ErrUnexpectedEOF) // the connection drops
	}()
	if err := f.svc.Cancel(ctx, f.ulli, u.ID); err != nil {
		t.Fatalf("cancel right after the connection dropped = %v", err)
	}
	<-result
	if _, err := Own(ctx, f.svc.q, f.ulli, u.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("upload after cancel = %v, want ErrNotFound", err)
	}
	// A request that is gone itself does not wait.
	u = f.create(f.ulli, "held.bin", 6)
	if !f.svc.lock(u.ID) {
		t.Fatal("fresh upload is locked")
	}
	defer f.svc.unlock(u.ID)
	gone, stop := context.WithCancel(ctx)
	stop()
	start := time.Now()
	if err := f.svc.Cancel(gone, f.ulli, u.ID); err == nil || time.Since(start) > time.Second {
		t.Errorf("cancel of a request that is gone = %v after %s", err, time.Since(start))
	}
}

func TestOnlyOneRequestWritesAtATime(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "slow.bin", 6)
	reader, writer := io.Pipe()
	result := make(chan error, 1)
	go func() {
		_, err := f.svc.Append(ctx, f.ulli, u.ID, 0, reader)
		result <- err
	}()
	if _, err := writer.Write([]byte("abc")); err != nil { // the first request is now inside
		t.Fatal(err)
	}
	if _, err := f.svc.Append(ctx, f.ulli, u.ID, 0, strings.NewReader("zzz")); !errors.Is(err, ErrBusy) {
		t.Errorf("second writer = %v, want ErrBusy", err)
	}
	if err := f.svc.Cancel(ctx, f.ulli, u.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("cancel during a write = %v, want ErrBusy", err)
	}
	writer.Write([]byte("def"))
	writer.Close()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.Get(ctx, f.ulli, u.ID)
	if err != nil || !got.Complete || got.BlobHash != hashOf("abcdef") {
		t.Errorf("upload = %+v (%v)", got, err)
	}
}

// brokenReader delivers its data and then fails like a dropped connection.
type brokenReader struct {
	data io.Reader
}

func (r *brokenReader) Read(p []byte) (int, error) {
	n, err := r.data.Read(p)
	if err == io.EOF {
		return n, errors.New("connection reset by peer")
	}
	return n, err
}

func TestInterruptedPieceIsKept(t *testing.T) {
	f := newFixture(t)
	content := strings.Repeat("0123456789", 100_000) // 1 MB, several buffers
	u := f.create(f.ulli, "big.txt", int64(len(content)))

	_, err := f.svc.Append(ctx, f.ulli, u.ID, 0, &brokenReader{data: strings.NewReader(content[:300_000])})
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("interrupted append = %v, want ErrInterrupted", err)
	}
	got, err := f.svc.Get(ctx, f.ulli, u.ID)
	if err != nil || got.Received != 300_000 || got.Complete {
		t.Fatalf("after the interruption = %+v (%v), want 300000 bytes kept", got, err)
	}
	// A cancelled request is an interruption as well.
	cancelled, cancel := context.WithCancel(ctx)
	pipeReader, pipeWriter := io.Pipe()
	go func() {
		pipeWriter.Write([]byte(content[300_000:500_000]))
		cancel()
		pipeWriter.CloseWithError(context.Canceled)
	}()
	if _, err := f.svc.Append(cancelled, f.ulli, u.ID, 300_000, pipeReader); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("cancelled append = %v, want ErrInterrupted", err)
	}
	got, _ = f.svc.Get(ctx, f.ulli, u.ID)
	if got.Received != 500_000 {
		t.Fatalf("after the cancelled request = %d bytes, want 500000", got.Received)
	}
	done := f.append(f.ulli, u.ID, got.Received, content[got.Received:])
	if !done.Complete || done.BlobHash != hashOf(content) {
		t.Errorf("finished upload = %+v, want hash %s", done, hashOf(content))
	}
}

// After a restart the upload continues from what the database knows: the
// hash state is restored, bytes written after the last checkpoint are cut.
func TestResumeAfterRestart(t *testing.T) {
	f := newFixture(t)
	content := strings.Repeat("abcdefghij", 50_000)
	u := f.create(f.ulli, "restart.bin", int64(len(content)))
	f.append(f.ulli, u.ID, 0, content[:200_000])

	// The process died after writing more to the file, before saving progress.
	part := filepath.Join(f.dir, "tmp", "upload-"+u.ID)
	file, err := os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	file.WriteString("bytes the database never heard of")
	file.Close()

	f.svc = f.service()
	got, err := f.svc.Get(ctx, f.ulli, u.ID)
	if err != nil || got.Received != 200_000 {
		t.Fatalf("after the restart = %+v (%v)", got, err)
	}
	done := f.append(f.ulli, u.ID, 200_000, content[200_000:])
	if !done.Complete || done.BlobHash != hashOf(content) {
		t.Fatalf("finished upload = %+v, want hash %s", done, hashOf(content))
	}
	if got := f.content(done.BlobHash); got != content {
		t.Error("stored content differs from what was sent")
	}
}

// A finished file whose completion was not recorded (crash at the very
// end) is completed by the next, empty piece.
func TestCompletionIsRetried(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "late.bin", 6)
	f.append(f.ulli, u.ID, 0, "abc")
	// All bytes arrive, but the upload is left as "received everything, not finished".
	row, _ := f.svc.q.GetUpload(ctx, u.ID)
	w, err := f.svc.openPart(row)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.copyFrom(ctx, f.svc, strings.NewReader("def")); err != nil {
		t.Fatal(err)
	}
	if err := w.close(ctx, f.svc); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.svc.Get(ctx, f.ulli, u.ID); got.Received != 6 || got.Complete {
		t.Fatalf("prepared state = %+v", got)
	}
	done := f.append(f.ulli, u.ID, 6, "")
	if !done.Complete || done.BlobHash != hashOf("abcdef") {
		t.Errorf("after the retry = %+v", done)
	}
}

func TestLostPartialFileEndsTheUpload(t *testing.T) {
	f := newFixture(t)
	u := f.create(f.ulli, "lost.bin", 10)
	f.append(f.ulli, u.ID, 0, "12345")
	if err := os.Remove(filepath.Join(f.dir, "tmp", "upload-"+u.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Append(ctx, f.ulli, u.ID, 5, strings.NewReader("67890")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("append without the partial file = %v, want ErrNotFound", err)
	}
	if _, err := f.svc.Get(ctx, f.ulli, u.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the broken upload still exists: %v", err)
	}
	if left := f.tempFiles(); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

func TestCleanupRemovesIdleUploads(t *testing.T) {
	f := newFixture(t)
	idle := f.create(f.ulli, "idle.bin", 10)
	f.append(f.ulli, idle.ID, 0, "12345")
	staged := f.create(f.ulli, "staged.bin", 3)
	staged = f.append(f.ulli, staged.ID, 0, "abc")

	f.clock = f.clock.Add(IdleTimeout - time.Hour)
	active := f.create(f.ulli, "active.bin", 10)
	f.append(f.ulli, active.ID, 0, "1")
	if n, err := f.svc.Cleanup(ctx); err != nil || n != 0 {
		t.Fatalf("cleanup before the timeout = %d (%v)", n, err)
	}

	f.clock = f.clock.Add(2 * time.Hour)
	n, err := f.svc.Cleanup(ctx)
	if err != nil || n != 2 {
		t.Fatalf("cleanup = %d (%v), want 2", n, err)
	}
	for _, id := range []string{idle.ID, staged.ID} {
		if _, err := f.svc.Get(ctx, f.ulli, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("idle upload %s still exists: %v", id, err)
		}
	}
	if got, err := f.svc.Get(ctx, f.ulli, active.ID); err != nil || got.Received != 1 {
		t.Errorf("active upload = %+v (%v)", got, err)
	}
	if left := f.tempFiles(); len(left) != 1 || left[0] != "upload-"+active.ID {
		t.Errorf("partial files = %v, want only the active one", left)
	}
	// The content of the staged upload lost its reference and goes after
	// the grace period of the store.
	blob, err := f.files.Stat(ctx, staged.BlobHash)
	if err != nil || blob.Refs != 0 {
		t.Fatalf("staged content = %+v (%v)", blob, err)
	}
	f.files = storage.New(f.dir, f.db) // real clock: the trigger stamped the real time
	if _, err := f.db.Exec("UPDATE blobs SET unreferenced_since = unreferenced_since - ?", int64((storage.Grace + time.Hour).Seconds())); err != nil {
		t.Fatal(err)
	}
	report, err := f.files.Cleanup(ctx, storage.Grace)
	if err != nil || report.Blobs != 1 {
		t.Errorf("store cleanup = %+v (%v), want the staged content removed", report, err)
	}
}

func TestCleanFilename(t *testing.T) {
	cases := map[string]string{
		"report.pdf":                         "report.pdf",
		"  spaced   out .txt ":               "spaced out .txt",
		"/etc/passwd":                        "passwd",
		`C:\Users\me\secret.docx`:            "secret.docx",
		"../../escape.sh":                    "escape.sh",
		"..":                                 "file",
		".":                                  "file",
		"":                                   "file",
		".htaccess":                          "htaccess",
		"...hidden":                          "hidden",
		"trailing.dots...":                   "trailing.dots",
		"new\nline\ttab.txt":                 "newlinetab.txt",
		"nul\x00byte.bin":                    "nulbyte.bin",
		"rtl\u202eexe.txt":                   "rtlexe.txt",
		`a<b>c:d"e|f?g*.txt`:                 "a_b_c_d_e_f_g_.txt",
		"Ünïcödé 文件.zip":                     "Ünïcödé 文件.zip",
		"bad\xffutf8.txt":                    "badutf8.txt",
		strings.Repeat("a", 300):             strings.Repeat("a", FilenameMaxLen),
		strings.Repeat("b", 300) + ".tar.gz": strings.Repeat("b", FilenameMaxLen-3) + ".gz",
	}
	for in, want := range cases {
		if got := CleanFilename(in); got != want {
			t.Errorf("CleanFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

// patternReader yields a fixed pseudo-random byte for every position, so a
// "file" of any size can be read from any offset without holding it.
type patternReader struct {
	pos, end int64
	// failAt makes the reader break off once pos reaches it (0 = never).
	failAt int64
}

func patternByte(pos int64) byte {
	x := uint64(pos)*0x9E3779B97F4A7C15 + 0x1234567
	return byte(x >> 56)
}

func (r *patternReader) Read(p []byte) (int, error) {
	if r.failAt > 0 && r.pos >= r.failAt {
		return 0, errors.New("connection lost")
	}
	if r.pos >= r.end {
		return 0, io.EOF
	}
	n := int64(len(p))
	if left := r.end - r.pos; n > left {
		n = left
	}
	if r.failAt > 0 && r.pos+n > r.failAt {
		n = r.failAt - r.pos
	}
	for i := int64(0); i < n; i++ {
		p[i] = patternByte(r.pos + i)
	}
	r.pos += n
	return int(n), nil
}

// The DoD case: a file of several hundred MB, the connection breaks in the
// middle, the server restarts, the upload continues and the result is
// byte for byte what was sent, while memory stays flat.
func TestLargeUploadSurvivesAnInterruptionWithFlatMemory(t *testing.T) {
	f := newFixture(t)
	const size = 320 << 20
	const breakAt = 137<<20 + 12345 // in the middle of a buffer, between checkpoints

	want := sha256.New()
	if _, err := io.Copy(want, &patternReader{end: size}); err != nil {
		t.Fatal(err)
	}
	wantHash := hex.EncodeToString(want.Sum(nil))

	u := f.create(f.ulli, "large.bin", size)

	var before, after runtime.MemStats
	var peak uint64
	stop := make(chan struct{})
	var watcher sync.WaitGroup
	watcher.Add(1)
	go func() { // sample the heap while the upload runs
		defer watcher.Done()
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				runtime.ReadMemStats(&m)
				if m.HeapInuse > peak {
					peak = m.HeapInuse
				}
			}
		}
	}()
	runtime.GC()
	runtime.ReadMemStats(&before)

	_, err := f.svc.Append(ctx, f.ulli, u.ID, 0, &patternReader{end: size, failAt: breakAt})
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("first attempt = %v, want ErrInterrupted", err)
	}
	f.svc = f.service() // the server restarts
	state, err := f.svc.Get(ctx, f.ulli, u.ID)
	if err != nil || state.Received != breakAt || state.Complete {
		t.Fatalf("state after the interruption = %+v (%v), want %d bytes", state, err, breakAt)
	}
	// The client asks where to continue and sends the rest.
	done, err := f.svc.Append(ctx, f.ulli, u.ID, state.Received, &patternReader{pos: state.Received, end: size})
	if err != nil {
		t.Fatalf("resumed attempt: %v", err)
	}

	runtime.ReadMemStats(&after)
	close(stop)
	watcher.Wait()

	if !done.Complete || done.Received != size || done.BlobHash != wantHash {
		t.Fatalf("finished upload = %+v, want hash %s", done, wantHash)
	}
	// The stored file is what was sent.
	file, err := f.files.Open(done.BlobHash)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stored := sha256.New()
	n, err := io.Copy(stored, file)
	if err != nil || n != size || hex.EncodeToString(stored.Sum(nil)) != wantHash {
		t.Errorf("stored file: %d bytes, hash ok = %v (%v)", n, hex.EncodeToString(stored.Sum(nil)) == wantHash, err)
	}

	// Flat memory: everything allocated for 320 MB of data is a few buffers.
	allocated := int64(after.TotalAlloc - before.TotalAlloc)
	if allocated > 16<<20 {
		t.Errorf("uploading %d MB allocated %d MB in total, want a small constant", size>>20, allocated>>20)
	}
	if grown := int64(peak) - int64(before.HeapInuse); grown > 16<<20 {
		t.Errorf("heap grew by %d MB during the upload, want it flat", grown>>20)
	}
	if left := f.tempFiles(); len(left) != 0 {
		t.Errorf("partial files left: %v", left)
	}
	t.Logf("320 MB uploaded in two attempts: %d KB allocated in total, heap peak +%d KB",
		allocated>>10, (int64(peak)-int64(before.HeapInuse))>>10)
}

// Binary data with every byte value round-trips and is not taken for text.
func TestBinaryContent(t *testing.T) {
	f := newFixture(t)
	data := make([]byte, 70_000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	u := f.create(f.ulli, "binary.dat", int64(len(data)))
	done, err := f.svc.Append(ctx, f.ulli, u.ID, 0, bytes.NewReader(data))
	if err != nil || !done.Complete {
		t.Fatalf("append = %+v (%v)", done, err)
	}
	sum := sha256.Sum256(data)
	if done.BlobHash != hex.EncodeToString(sum[:]) || done.ContentType != "application/octet-stream" {
		t.Errorf("binary upload = %+v", done)
	}
}
