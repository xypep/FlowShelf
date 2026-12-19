package backup

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/testutil"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/migrations"
)

var ctx = context.Background()

type fixture struct {
	t     *testing.T
	dir   string
	db    *sql.DB
	files *storage.Store
	svc   *Service
	clock time.Time
}

func newFixture(t *testing.T, keep int, interval time.Duration) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), db: testutil.NewDB(t), clock: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)}
	f.files = storage.New(f.dir, f.db)
	inst := transfer.NewInstance(f.db, f.files, migrations.FS)
	f.svc = New(f.dir, f.db, f.files, inst, keep, interval)
	f.svc.now = func() time.Time { return f.clock }
	f.exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('root', 'x', 'active', 'admin', 0, 0)`)
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f *fixture) setting(value string) {
	f.t.Helper()
	f.exec(`INSERT INTO settings (key, value, updated_at) VALUES ('test.value', ?, 0)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, value)
}

func (f *fixture) current() string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(`SELECT value FROM settings WHERE key = 'test.value'`).Scan(&v); err != nil {
		f.t.Fatal(err)
	}
	return v
}

// stored puts content into the store with a reference, as a file of an
// entry would have.
func (f *fixture) stored(content string) storage.Blob {
	f.t.Helper()
	b, err := f.files.Put(ctx, strings.NewReader(content))
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`UPDATE blobs SET refs = refs + 1, unreferenced_since = NULL WHERE hash = ?`, b.Hash)
	return b
}

// unref drops the last reference to a file, longer ago than the grace
// period of the store (whose clock is the real one).
func (f *fixture) unref(hash string) {
	f.exec(`UPDATE blobs SET refs = 0, unreferenced_since = ? WHERE hash = ?`, time.Now().Add(-2*storage.Grace).Unix(), hash)
}

func (f *fixture) backup(reason string) Backup {
	f.t.Helper()
	f.clock = f.clock.Add(time.Minute)
	b, err := f.svc.Create(ctx, reason)
	if err != nil {
		f.t.Fatalf("backup: %v", err)
	}
	return b
}

func TestBackupHoldsDatabaseAndIndex(t *testing.T) {
	f := newFixture(t, 7, 24*time.Hour)
	f.setting("first")
	kept := f.stored("a file of an entry")
	f.stored("another file")
	loose, _ := f.files.Put(ctx, strings.NewReader("referenced by nothing"))
	f.exec(`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at) VALUES ('t', 1, 0, 0, 9999999999)`)

	b := f.backup(Manual)
	if b.Name != "20261217-100100" || b.Info.Reason != Manual || b.Info.Format != Format || b.Info.Files != 2 ||
		b.Info.FileBytes != int64(len("a file of an entry")+len("another file")) || b.Info.Counts["accounts"] != 1 || b.DatabaseBytes == 0 {
		t.Errorf("backup = %+v", b)
	}
	folder := filepath.Join(f.dir, DirName, b.Name)
	for _, name := range []string{databaseName, indexName, infoName} {
		if _, err := os.Stat(filepath.Join(folder, name)); err != nil {
			t.Errorf("%s missing: %v", name, err)
		}
	}
	index, err := f.svc.index(b.Name)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]bool{}
	for _, file := range index {
		hashes[file.Hash] = true
	}
	if len(index) != 2 || !hashes[kept.Hash] || hashes[loose.Hash] {
		t.Errorf("index = %+v", index)
	}
	// The copy is a database of its own, without sessions, without a journal.
	copyDB, err := sql.Open("sqlite", "file:"+filepath.Join(folder, databaseName)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var sessions int
	var value string
	if err := copyDB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Errorf("sessions in the copy: %d, %v", sessions, err)
	}
	if err := copyDB.QueryRow(`SELECT value FROM settings WHERE key = 'test.value'`).Scan(&value); err != nil || value != "first" {
		t.Errorf("setting in the copy = %q, %v", value, err)
	}
	// Nothing half-written is left beside it.
	entries, _ := os.ReadDir(filepath.Join(f.dir, DirName))
	if len(entries) != 1 {
		t.Errorf("backup folder holds %d entries", len(entries))
	}
	tmp, _ := f.files.TempDir()
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestOldBackupsArePruned(t *testing.T) {
	f := newFixture(t, 3, 24*time.Hour)
	var names []string
	for i := 0; i < 5; i++ {
		names = append(names, f.backup(Scheduled).Name)
	}
	list, err := f.svc.List()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range list {
		got = append(got, b.Name)
	}
	if strings.Join(got, ",") != strings.Join([]string{names[4], names[3], names[2]}, ",") {
		t.Errorf("kept %v, want the newest three of %v", got, names)
	}
	// Two backups in the same second get their own folders.
	f.clock = f.clock.Add(time.Minute)
	a, err := f.svc.Create(ctx, Manual)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.svc.Create(ctx, Manual)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name == b.Name || !strings.HasPrefix(b.Name, a.Name) {
		t.Errorf("same second: %s and %s", a.Name, b.Name)
	}
	// Folders that are not backups are left alone and not listed.
	os.MkdirAll(filepath.Join(f.dir, DirName, "my notes"), 0o750)
	os.MkdirAll(filepath.Join(f.dir, DirName, "20260101-000000"), 0o750) // no backup.json
	list, _ = f.svc.List()
	if len(list) != 3 {
		t.Errorf("%d backups listed, want 3", len(list))
	}
	if _, err := os.Stat(filepath.Join(f.dir, DirName, "my notes")); err != nil {
		t.Error("a foreign folder was removed")
	}
	if _, err := f.svc.Get("../" + DirName); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get of a path = %v", err)
	}
}

func TestFilesABackupNeedsSurviveCleanup(t *testing.T) {
	f := newFixture(t, 2, 24*time.Hour)
	old := f.stored("only in the oldest backup")
	f.backup(Scheduled)
	// The entry goes; its file loses the last reference.
	f.unref(old.Hash)
	if _, err := f.files.Cleanup(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.Path(old.Hash); err != nil {
		t.Fatal("a file the backup needs was removed")
	}
	// Two newer backups push the old one out; then the file may go.
	f.backup(Scheduled)
	f.backup(Scheduled)
	if _, err := f.files.Cleanup(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.Path(old.Hash); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("file no backup needs any more: %v", err)
	}
}

func TestRestore(t *testing.T) {
	f := newFixture(t, 3, 24*time.Hour)
	f.setting("as backed up")
	file := f.stored("file of the backup")
	target := f.backup(Scheduled)

	f.setting("changed later")
	newer := f.stored("file added later")
	f.unref(file.Hash) // the entry with the old file was deleted
	f.exec(`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at) VALUES ('t', 1, 0, 0, 9999999999)`)

	f.clock = f.clock.Add(time.Minute)
	before, restored, err := f.svc.Restore(ctx, target.Name)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.Name != target.Name || before.Info.Reason != BeforeRestore {
		t.Errorf("restore = %+v, before = %+v", restored, before)
	}
	if got := f.current(); got != "as backed up" {
		t.Errorf("setting after restore = %q", got)
	}
	var refs int
	if err := f.db.QueryRow(`SELECT refs FROM blobs WHERE hash = ?`, file.Hash).Scan(&refs); err != nil || refs != 1 {
		t.Errorf("file of the backup: refs %d, %v", refs, err)
	}
	var sessions int
	f.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions)
	if sessions != 0 {
		t.Errorf("%d sessions after restore", sessions)
	}
	// The file added later is not in the restored database, but the
	// backup made before the restore needs it: it stays.
	if _, err := f.files.Cleanup(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.Path(newer.Hash); err != nil {
		t.Error("the file of the state before the restore was removed")
	}
	// And the restore can be undone.
	if _, _, err := f.svc.Restore(ctx, before.Name); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := f.current(); got != "changed later" {
		t.Errorf("setting after undo = %q", got)
	}
}

func TestRestoreRefusesWhatIsNotComplete(t *testing.T) {
	f := newFixture(t, 3, 24*time.Hour)
	f.setting("current")
	file := f.stored("will go missing")
	b := f.backup(Scheduled)
	path, _ := f.files.Path(file.Hash)
	os.Remove(path)

	if _, _, err := f.svc.Restore(ctx, b.Name); !errors.As(err, &ErrMissingFiles{}) {
		t.Fatalf("restore with a missing file = %v", err)
	}
	list, _ := f.svc.List()
	if len(list) != 1 || f.current() != "current" {
		t.Errorf("a refused restore changed something: %d backups, setting %q", len(list), f.current())
	}
	if _, _, err := f.svc.Restore(ctx, "20991231-000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown backup = %v", err)
	}

	// A damaged database is refused before the tables are touched.
	os.WriteFile(path, []byte("will go missing"), 0o640) // put back
	damaged := f.backup(Scheduled)
	os.WriteFile(filepath.Join(f.dir, DirName, damaged.Name, databaseName), []byte("not a database"), 0o640)
	if _, _, err := f.svc.Restore(ctx, damaged.Name); err == nil {
		t.Fatal("restore of a damaged database succeeded")
	}
	if f.current() != "current" {
		t.Errorf("setting after a failed restore = %q", f.current())
	}
}

func TestSchedule(t *testing.T) {
	f := newFixture(t, 3, 6*time.Hour)
	if due, _ := f.svc.Due(); !due.Equal(f.clock) {
		t.Errorf("first backup due %v, want now", due)
	}
	b := f.backup(Scheduled)
	if due, _ := f.svc.Due(); !due.Equal(b.Info.CreatedAt.Add(6 * time.Hour)) {
		t.Errorf("next due %v", due)
	}
	// Off: never due, Run returns at once.
	off := New(f.dir, f.db, f.files, nil, 3, 0)
	if due, _ := off.Due(); !due.IsZero() {
		t.Errorf("due with backups off = %v", due)
	}
	off.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Millisecond)

	// Run makes the backup that is due (missed while the server was off)
	// and then waits for the next one.
	f.clock = f.clock.Add(7 * time.Hour)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.svc.Run(runCtx, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Millisecond)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, _ := f.svc.List()
		if len(list) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the missed backup was not made")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if list, _ := f.svc.List(); len(list) != 2 {
		t.Errorf("%d backups, want exactly one more", len(list))
	}
}

// With only one backup kept, the backup made before a restore must not
// push out the one being restored.
func TestRestoreWhenOnlyOneIsKept(t *testing.T) {
	f := newFixture(t, 1, 24*time.Hour)
	f.setting("old")
	target := f.backup(Scheduled)
	f.setting("new")
	f.clock = f.clock.Add(time.Minute)
	before, _, err := f.svc.Restore(ctx, target.Name)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if f.current() != "old" {
		t.Errorf("setting after restore = %q", f.current())
	}
	// Afterwards the number to keep holds again: the newest stays.
	list, _ := f.svc.List()
	if len(list) != 1 || list[0].Name != before.Name {
		t.Errorf("backups after restore: %+v", list)
	}
}

// A new instance gets no automatic backup until its first account exists,
// and a backup without accounts is not restored.
func TestNothingToKeepWithoutAccounts(t *testing.T) {
	f := newFixture(t, 3, 6*time.Hour)
	f.exec(`DELETE FROM users`)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.svc.Run(runCtx, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Millisecond)
	}()
	time.Sleep(100 * time.Millisecond)
	if list, _ := f.svc.List(); len(list) != 0 {
		t.Errorf("%d backups of an instance without accounts", len(list))
	}
	f.exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('root', 'x', 'active', 'admin', 0, 0)`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if list, _ := f.svc.List(); len(list) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no backup once the first account exists")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	// Made by hand before the setup: kept, but not restored.
	f.exec(`DELETE FROM users`)
	empty := f.backup(Manual)
	f.exec(`INSERT INTO users (username, password_hash, status, role, created_at, updated_at) VALUES ('root', 'x', 'active', 'admin', 0, 0)`)
	if _, _, err := f.svc.Restore(ctx, empty.Name); !errors.Is(err, ErrNoAccounts) {
		t.Errorf("restore of a backup without accounts = %v", err)
	}
	if list, _ := f.svc.List(); len(list) != 2 {
		t.Errorf("a refused restore made a backup: %d", len(list))
	}
}
