package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/xypep/flowshelf/migrations"
)

func openTemp(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", FileName)
	conn, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, path
}

func sqlFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return fsys
}

func TestOpenAppliesPragmas(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()

	var journal string
	if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" {
		t.Errorf("journal_mode = %q, want wal", journal)
	}
	var foreignKeys, busyTimeout int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatal(err)
	}
	if busyTimeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busyTimeout)
	}
}

func TestForeignKeysAreEnforcedOnEveryConnection(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE parent (id INTEGER PRIMARY KEY);
		CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id));`); err != nil {
		t.Fatal(err)
	}
	// Use several pooled connections at once; each must reject the orphan row.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := conn.ExecContext(ctx, `INSERT INTO child (parent_id) VALUES (999)`); err == nil {
				t.Error("orphan insert succeeded; foreign keys are not enforced")
			}
		}()
	}
	wg.Wait()
}

func TestFTS5IsAvailable(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `CREATE VIRTUAL TABLE probe USING fts5(body);
		INSERT INTO probe (body) VALUES ('warm beige shelf');`); err != nil {
		t.Fatalf("FTS5 not usable: %v", err)
	}
	var hits int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM probe WHERE probe MATCH 'shelf'`).Scan(&hits); err != nil || hits != 1 {
		t.Fatalf("FTS5 query: hits=%d err=%v", hits, err)
	}
}

func TestMigrateFreshDatabase(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	fsys := sqlFS(map[string]string{
		"0001_one.sql": `CREATE TABLE one (id INTEGER PRIMARY KEY);`,
		"0002_two.sql": `CREATE TABLE two (id INTEGER PRIMARY KEY); INSERT INTO two (id) VALUES (7);`,
		"README.md":    "ignored",
	})
	applied, err := Migrate(ctx, conn, fsys)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if applied != 2 {
		t.Errorf("applied = %d, want 2", applied)
	}
	if v, _ := CurrentVersion(ctx, conn); v != 2 {
		t.Errorf("version = %d, want 2", v)
	}
	var id int
	if err := conn.QueryRowContext(ctx, `SELECT id FROM two`).Scan(&id); err != nil || id != 7 {
		t.Errorf("multi-statement migration not fully applied: id=%d err=%v", id, err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	fsys := sqlFS(map[string]string{"0001_one.sql": `CREATE TABLE one (id INTEGER PRIMARY KEY);`})
	for run := 1; run <= 3; run++ {
		applied, err := Migrate(ctx, conn, fsys)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if want := map[bool]int{true: 1, false: 0}[run == 1]; applied != want {
			t.Errorf("run %d: applied = %d, want %d", run, applied, want)
		}
	}
	var rows int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("schema_migrations rows = %d (err %v), want 1", rows, err)
	}
}

func TestMigrateExistingDatabaseKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	ctx := context.Background()

	// First start with the old build: one migration, then some data.
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := sqlFS(map[string]string{"0001_notes.sql": `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL);`})
	if _, err := Migrate(ctx, conn, old); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO notes (body) VALUES ('keep me')`); err != nil {
		t.Fatal(err)
	}
	conn.Close()

	// Restart with a newer build that adds a second migration.
	conn, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	newer := sqlFS(map[string]string{
		"0001_notes.sql":  `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL);`,
		"0002_pinned.sql": `ALTER TABLE notes ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;`,
	})
	applied, err := Migrate(ctx, conn, newer)
	if err != nil {
		t.Fatalf("Migrate on existing database: %v", err)
	}
	if applied != 1 {
		t.Errorf("applied = %d, want only the new migration", applied)
	}
	var body string
	var pinned int
	if err := conn.QueryRowContext(ctx, `SELECT body, pinned FROM notes`).Scan(&body, &pinned); err != nil {
		t.Fatal(err)
	}
	if body != "keep me" || pinned != 0 {
		t.Errorf("existing row changed: body=%q pinned=%d", body, pinned)
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	fsys := sqlFS(map[string]string{
		"0001_ok.sql":     `CREATE TABLE ok (id INTEGER PRIMARY KEY);`,
		"0002_broken.sql": `CREATE TABLE half (id INTEGER PRIMARY KEY); CREATE TABLE ok (id INTEGER);`,
	})
	applied, err := Migrate(ctx, conn, fsys)
	if err == nil || !strings.Contains(err.Error(), "0002_broken") {
		t.Fatalf("err = %v, want failure naming the migration", err)
	}
	if applied != 1 {
		t.Errorf("applied = %d, want 1", applied)
	}
	if v, _ := CurrentVersion(ctx, conn); v != 1 {
		t.Errorf("version = %d, want 1", v)
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'half'`).Scan(&count); err != nil || count != 0 {
		t.Errorf("table from failed migration still exists (count=%d err=%v)", count, err)
	}
}

func TestMigrateRejectsNewerDatabase(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	two := sqlFS(map[string]string{
		"0001_a.sql": `CREATE TABLE a (id INTEGER PRIMARY KEY);`,
		"0002_b.sql": `CREATE TABLE b (id INTEGER PRIMARY KEY);`,
	})
	if _, err := Migrate(ctx, conn, two); err != nil {
		t.Fatal(err)
	}
	one := sqlFS(map[string]string{"0001_a.sql": `CREATE TABLE a (id INTEGER PRIMARY KEY);`})
	if _, err := Migrate(ctx, conn, one); err == nil || !strings.Contains(err.Error(), "newer FlowShelf build") {
		t.Fatalf("err = %v, want downgrade protection", err)
	}
}

func TestLoadMigrationsRejectsGapsAndDuplicates(t *testing.T) {
	gap := sqlFS(map[string]string{"0001_a.sql": "SELECT 1;", "0003_c.sql": "SELECT 1;"})
	if _, err := LoadMigrations(gap); err == nil {
		t.Error("gap in versions was accepted")
	}
	dup := sqlFS(map[string]string{"0001_a.sql": "SELECT 1;", "0001_b.sql": "SELECT 1;"})
	if _, err := LoadMigrations(dup); err == nil {
		t.Error("duplicate version was accepted")
	}
}

// The real, embedded migrations must apply cleanly and be repeatable.
func TestEmbeddedMigrations(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	applied, err := Migrate(ctx, conn, migrations.FS)
	if err != nil {
		t.Fatalf("embedded migrations: %v", err)
	}
	if applied == 0 {
		t.Fatal("no embedded migrations found")
	}
	if again, err := Migrate(ctx, conn, migrations.FS); err != nil || again != 0 {
		t.Fatalf("second run: applied=%d err=%v", again, err)
	}
}

// upTo returns the embedded migrations with a version of at most max.
func upTo(t *testing.T, max string) fstest.MapFS {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{}
	for _, name := range names {
		if name[:4] > max {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data}
	}
	return fsys
}

// Migration 0015 rebuilds the table of files. An archive that already has
// files keeps them, as the first version of their entry, and the reference
// counts of the content stay right.
func TestVersionsMigrationKeepsExistingFiles(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, conn, upTo(t, "0014")); err != nil {
		t.Fatalf("migrations up to 0014: %v", err)
	}
	hashA, hashB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	seed := []string{
		`INSERT INTO users (id, username, password_hash, status, role, created_at, updated_at) VALUES (1, 'ulli', 'x', 'active', 'uploader', 1, 1)`,
		`INSERT INTO categories (id, slug, name, path, created_at, updated_at) VALUES (1, 'games', 'Games', 'games', 1, 1)`,
		`INSERT INTO entries (id, category_id, owner_id, title, created_at, updated_at) VALUES (7, 1, 1, 'With files', 50, 50), (8, 1, 1, 'Without', 60, 60), (9, 1, 1, 'One file', 70, 70)`,
		`INSERT INTO blobs (hash, size, refs, created_at, unreferenced_since) VALUES ('` + hashA + `', 3, 0, 1, 1), ('` + hashB + `', 5, 0, 1, 1)`,
		// The triggers of 0011 count the references: A twice, B once.
		`INSERT INTO entry_files (id, entry_id, blob_hash, name, size, content_type, position, created_at, downloads) VALUES
			(21, 7, '` + hashA + `', 'farm.txt', 3, 'text/plain', 0, 120, 4),
			(22, 7, '` + hashB + `', 'readme.txt', 5, 'text/plain', 1, 100, 0),
			(23, 9, '` + hashA + `', 'farm.txt', 3, 'text/plain', 0, 300, 9)`,
	}
	for _, statement := range seed {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	if _, err := Migrate(ctx, conn, migrations.FS); err != nil {
		t.Fatalf("remaining migrations: %v", err)
	}

	rows, err := conn.QueryContext(ctx, `
		SELECT f.id, f.entry_id, v.entry_id, v.label, v.created_at, f.name, f.downloads, f.position
		FROM entry_files f JOIN entry_versions v ON v.id = f.version_id ORDER BY f.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id, entry, versionEntry, created, downloads, position int64
		var label, name string
		if err := rows.Scan(&id, &entry, &versionEntry, &label, &created, &name, &downloads, &position); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d:%d/%d %s@%d %s dl=%d pos=%d", id, entry, versionEntry, label, created, name, downloads, position))
	}
	want := []string{
		"21:7/7 v1@100 farm.txt dl=4 pos=0", // the version is as old as the oldest file
		"22:7/7 v1@100 readme.txt dl=0 pos=1",
		"23:9/9 v1@300 farm.txt dl=9 pos=0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("files after the migration:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var versions, keeping int
	if err := conn.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM entry_versions), (SELECT COUNT(*) FROM entries WHERE keep_versions)`).Scan(&versions, &keeping); err != nil {
		t.Fatal(err)
	}
	if versions != 2 || keeping != 3 {
		t.Errorf("%d versions (want 2: none for the entry without files), %d entries keep older versions (want 3)", versions, keeping)
	}

	refs := func(hash string) (n int64) {
		t.Helper()
		if err := conn.QueryRowContext(ctx, `SELECT refs FROM blobs WHERE hash = ?`, hash).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if refs(hashA) != 2 || refs(hashB) != 1 {
		t.Errorf("refs after the migration: A %d (want 2), B %d (want 1)", refs(hashA), refs(hashB))
	}
	// The rebuilt table counts references like the old one did.
	if _, err := conn.ExecContext(ctx, `DELETE FROM entries WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	if refs(hashA) != 1 || refs(hashB) != 0 {
		t.Errorf("refs after deleting an entry: A %d (want 1), B %d (want 0)", refs(hashA), refs(hashB))
	}
	// A file name is unique within a version now, not within the entry.
	if _, err := conn.ExecContext(ctx, `INSERT INTO entry_versions (id, entry_id, label, created_at) VALUES (90, 9, 'v2', 400)`); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at) VALUES (9, 90, '` + hashA + `', 'farm.txt', 3, 'text/plain', 0, 400)`
	if _, err := conn.ExecContext(ctx, insert); err != nil {
		t.Errorf("same name in the next version: %v", err)
	}
	if _, err := conn.ExecContext(ctx, insert); !IsUniqueViolation(err) {
		t.Errorf("same name twice in one version: %v", err)
	}
}

func TestInTxRollsBackOnError(t *testing.T) {
	conn, _ := openTemp(t)
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	wantErr := sql.ErrNoRows
	err := InTx(ctx, conn, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO t (id) VALUES (1)`); err != nil {
			return err
		}
		return wantErr
	})
	if err != wantErr {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&count); err != nil || count != 0 {
		t.Errorf("rows after rollback = %d (err %v)", count, err)
	}
}
