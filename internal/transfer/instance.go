package transfer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/version"
)

// ErrNotAdmin is returned when someone other than an admin asks for the
// instance export.
var ErrNotAdmin = errors.New("only admins can export the instance")

// confidentialNote is put into every instance export next to the data.
const confidentialNote = `CONFIDENTIAL - FlowShelf instance export

This file holds a complete copy of a FlowShelf instance: every entry and
file, every account with its password hash and e-mail address, invites,
settings and statistics. Repository tokens are sealed and can only be read
with the secret key of the instance that wrote the export.

Keep it as private as the server itself. Restore it on a new instance
(setup page, or "flowshelf restore <file>"); set the same secret_key there
so that stored repository tokens keep working.
`

// Instance exports and restores a whole instance.
type Instance struct {
	db         *sql.DB
	files      *storage.Store
	migrations fs.FS
	now        func() time.Time
}

// NewInstance creates the instance exporter. migrations are the schema
// migrations of this build; a restored copy is brought up to date with them.
func NewInstance(conn *sql.DB, files *storage.Store, migrations fs.FS) *Instance {
	return &Instance{db: conn, files: files, migrations: migrations, now: time.Now}
}

// Snapshot is a consistent copy of the database, ready to be written out
// together with the stored files. Close removes the copy.
type Snapshot struct {
	Manifest Manifest
	Name     string

	files  *storage.Store
	dbPath string
	blobs  []blobRow
}

type blobRow struct {
	hash string
	size int64
}

// StoredFile is a file of the content store a copy refers to.
type StoredFile struct {
	Hash string `json:"sha256"`
	Size int64  `json:"size"`
}

// DatabasePath is where the copy of the database is; a backup moves it
// away, which Close then does not mind.
func (s *Snapshot) DatabasePath() string { return s.dbPath }

// Files lists the stored files the copy refers to.
func (s *Snapshot) Files() []StoredFile {
	out := make([]StoredFile, len(s.blobs))
	for i, b := range s.blobs {
		out[i] = StoredFile{Hash: b.hash, Size: b.size}
	}
	return out
}

// Close removes the database copy.
func (s *Snapshot) Close() error {
	if err := os.Remove(s.dbPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Prepare copies the database for an export. Sessions and unfinished
// uploads are left out; so is content nothing refers to any more. Only
// admins may export the instance (the caller asks for the password again).
func (i *Instance) Prepare(ctx context.Context, subject authz.Subject) (*Snapshot, error) {
	if subject.Level != authz.Admin {
		return nil, ErrNotAdmin
	}
	snap, err := i.Copy(ctx)
	if err != nil {
		return nil, err
	}
	snap.Name = "flowshelf-" + snap.Manifest.CreatedAt.Format("2006-01-02") + "-instance-CONFIDENTIAL.zip"
	return snap, nil
}

// Copy makes the consistent copy of the database an export or a backup
// is made of, without sessions, unfinished uploads and content nothing
// refers to. It checks no rights: the automatic backup runs as nobody.
func (i *Instance) Copy(ctx context.Context) (*Snapshot, error) {
	dir, err := i.files.TempDir()
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("%s/export-%d.sqlite", dir, i.now().UnixNano())
	if _, err := i.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return nil, fmt.Errorf("copy database: %w", err)
	}
	snap := &Snapshot{files: i.files, dbPath: path}
	if err := snap.trim(ctx); err != nil {
		snap.Close()
		return nil, err
	}
	now := i.now().UTC().Truncate(time.Second)
	snap.Manifest.Format, snap.Manifest.Version, snap.Manifest.Kind = Format, FormatVersion, KindInstance
	snap.Manifest.CreatedAt, snap.Manifest.App, snap.Manifest.Confidential = now, version.Version, true
	if err := snap.describe(ctx); err != nil {
		snap.Close()
		return nil, err
	}
	return snap, nil
}

// trim takes out of the copy what does not belong into an export.
func (s *Snapshot) trim(ctx context.Context) error {
	conn, err := db.Open(s.dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, stmt := range []string{
		`DELETE FROM sessions`,
		// Unfinished and unattached uploads live in files outside the store.
		`DELETE FROM uploads`,
		`DELETE FROM blobs WHERE refs = 0`,
		// Which content the backups of this instance need is no part of a copy.
		`DELETE FROM backup_files`,
	} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("prepare database copy: %w", err)
		}
	}
	rows, err := conn.QueryContext(ctx, `SELECT hash, size FROM blobs ORDER BY hash`)
	if err != nil {
		return fmt.Errorf("list stored content: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b blobRow
		if err := rows.Scan(&b.hash, &b.size); err != nil {
			return fmt.Errorf("list stored content: %w", err)
		}
		s.blobs = append(s.blobs, b)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list stored content: %w", err)
	}
	// One file without a journal beside it.
	for _, stmt := range []string{`VACUUM`, `PRAGMA journal_mode = DELETE`} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("compact database copy: %w", err)
		}
	}
	return nil
}

func (s *Snapshot) describe(ctx context.Context) error {
	conn, err := db.Open(s.dbPath)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA journal_mode = DELETE`)
		conn.Close()
	}()
	if s.Manifest.Schema, err = db.CurrentVersion(ctx, conn); err != nil {
		return err
	}
	s.Manifest.Counts = map[string]int{"files": len(s.blobs)}
	for key, table := range map[string]string{"accounts": "users", "categories": "categories", "entries": "entries"} {
		var n int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			return fmt.Errorf("count %s: %w", table, err)
		}
		s.Manifest.Counts[key] = n
	}
	return nil
}

// WriteTo streams the export: manifest, note, database, stored files.
func (s *Snapshot) WriteTo(ctx context.Context, w io.Writer) error {
	zw := newWriter(w, s.files, s.Manifest.CreatedAt)
	if err := zw.json(ManifestName, s.Manifest); err != nil {
		return err
	}
	if err := zw.text("CONFIDENTIAL.txt", confidentialNote); err != nil {
		return err
	}
	if err := s.writeDatabase(zw); err != nil {
		return err
	}
	for _, b := range s.blobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := zw.blob(blobName(b.hash), b.hash, false); err != nil {
			return err
		}
	}
	return zw.close()
}

func (s *Snapshot) writeDatabase(zw *writer) error {
	f, err := os.Open(s.dbPath)
	if err != nil {
		return fmt.Errorf("open database copy: %w", err)
	}
	defer f.Close()
	out, err := zw.create(DatabaseName, true)
	if err != nil {
		return fmt.Errorf("add database: %w", err)
	}
	if _, err := io.Copy(out, f); err != nil {
		return fmt.Errorf("write database: %w", err)
	}
	return nil
}

// Restore fills a new instance (no accounts yet) from an instance export:
// it stores every file, brings the copied database up to this build's
// schema and replaces the content of every table with it.
func (i *Instance) Restore(ctx context.Context, path string) (Manifest, error) {
	a, err := Open(path, KindInstance)
	if err != nil {
		return Manifest{}, err
	}
	defer a.Close()
	known, err := db.LoadMigrations(i.migrations)
	if err != nil {
		return Manifest{}, err
	}
	if a.Manifest.Schema > len(known) {
		return Manifest{}, problem("This export was made by a newer FlowShelf (database version %d). Update this instance first.", a.Manifest.Schema)
	}
	if err := i.checkEmpty(ctx); err != nil {
		return Manifest{}, err
	}
	copyPath, err := i.extractDatabase(a)
	if err != nil {
		return Manifest{}, err
	}
	defer os.Remove(copyPath)
	blobs, err := i.prepareCopy(ctx, copyPath)
	if err != nil {
		return Manifest{}, err
	}
	for _, b := range blobs {
		if err := i.storeBlob(ctx, a, b); err != nil {
			return Manifest{}, err
		}
	}
	if err := i.replaceTables(ctx, copyPath); err != nil {
		return Manifest{}, err
	}
	return a.Manifest, nil
}

func (i *Instance) checkEmpty(ctx context.Context) error {
	var n int
	if err := i.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return fmt.Errorf("count accounts: %w", err)
	}
	if n > 0 {
		return ErrNotEmpty
	}
	return nil
}

// A database in an export holds no file contents, so it is small and does
// not pack down to nothing: these bounds stop a crafted archive (a "zip
// bomb") from filling the disk. The ZIP reader refuses data beyond the
// size an entry declares.
const (
	maxDatabaseBytes = 16 << 30
	maxDatabaseRatio = 1000
)

func (i *Instance) extractDatabase(a *Archive) (string, error) {
	f, err := a.file(DatabaseName, -1)
	if err != nil {
		return "", err
	}
	if f.UncompressedSize64 > maxDatabaseBytes || f.UncompressedSize64 > maxDatabaseRatio*f.CompressedSize64+(1<<20) {
		return "", problem("The export is damaged: its database is larger than it can be.")
	}
	dir, err := i.files.TempDir()
	if err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, "restore-*.sqlite")
	if err != nil {
		return "", fmt.Errorf("create database copy: %w", err)
	}
	rc, err := f.Open()
	if err == nil {
		_, err = io.Copy(out, rc)
		rc.Close()
	}
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		os.Remove(out.Name())
		return "", problem("The export is damaged: its database cannot be read.")
	}
	return out.Name(), nil
}

// prepareCopy checks the copied database, migrates it and lists the stored
// content it refers to.
func (i *Instance) prepareCopy(ctx context.Context, path string) ([]blobRow, error) {
	conn, err := db.Open(path)
	if err != nil {
		return nil, problem("The export is damaged: its database cannot be opened.")
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA journal_mode = DELETE`)
		conn.Close()
	}()
	var check string
	if err := conn.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		return nil, problem("The export is damaged: its database does not pass the integrity check.")
	}
	if _, err := db.Migrate(ctx, conn, i.migrations); err != nil {
		return nil, fmt.Errorf("update restored database: %w", err)
	}
	rows, err := conn.QueryContext(ctx, `SELECT hash, size FROM blobs ORDER BY hash`)
	if err != nil {
		return nil, fmt.Errorf("list stored content: %w", err)
	}
	defer rows.Close()
	var blobs []blobRow
	for rows.Next() {
		var b blobRow
		if err := rows.Scan(&b.hash, &b.size); err != nil {
			return nil, fmt.Errorf("list stored content: %w", err)
		}
		blobs = append(blobs, b)
	}
	return blobs, rows.Err()
}

func (i *Instance) storeBlob(ctx context.Context, a *Archive, b blobRow) error {
	if !storage.ValidHash(b.hash) {
		return problem("The export is damaged: it names stored content that is not valid.")
	}
	f, err := a.file(blobName(b.hash), b.size)
	if err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return problem("The export is damaged: %s cannot be read.", f.Name)
	}
	defer rc.Close()
	stored, err := i.files.Put(ctx, io.LimitReader(rc, b.size+1))
	if err != nil {
		return fmt.Errorf("store %s: %w", f.Name, err)
	}
	if stored.Hash != b.hash {
		return problem("The export is damaged: %s does not hold what its name says.", f.Name)
	}
	return nil
}

// RestoreDatabase replaces the content of every table with that of a
// database copy (a backup) whose stored files are already in the store:
// have checks each of them before anything changes. The copy itself is
// left as it is. Sessions end: an account ID may mean another person in
// the restored data.
func (i *Instance) RestoreDatabase(ctx context.Context, path string, have func(StoredFile) error) error {
	dir, err := i.files.TempDir()
	if err != nil {
		return err
	}
	copyPath, err := copyFile(path, dir)
	if err != nil {
		return err
	}
	defer os.Remove(copyPath)
	blobs, err := i.prepareCopy(ctx, copyPath)
	if err != nil {
		return err
	}
	for _, b := range blobs {
		if err := have(StoredFile{Hash: b.hash, Size: b.size}); err != nil {
			return err
		}
	}
	return i.replaceTables(ctx, copyPath)
}

// copyFile copies a file into dir and returns the path of the copy.
func copyFile(path, dir string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, "restore-*.sqlite")
	if err != nil {
		return "", fmt.Errorf("create database copy: %w", err)
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(out.Name())
		return "", fmt.Errorf("copy database: %w", err)
	}
	return out.Name(), nil
}

// replaceTables swaps the content of every table for that of the copy,
// in one transaction. Foreign keys are checked once at the end: the copy
// is complete, the order of the tables does not matter then. Tables go in
// the order they were created, so the check of entry files against their
// versions finds the versions in place; stored content goes last because
// inserting files and pictures counts references on it.
func (i *Instance) replaceTables(ctx context.Context, copyPath string) error {
	conn, err := i.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("reserve connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("pause foreign keys: %w", err)
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`)
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS src`, copyPath); err != nil {
		return fmt.Errorf("attach restored database: %w", err)
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `DETACH DATABASE src`)

	tables, err := copiedTables(ctx, conn)
	if err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin restore: %w", err)
	}
	defer tx.Rollback()
	// Nobody stays signed in: the accounts may be others now.
	if _, err := tx.ExecContext(ctx, `DELETE FROM main.sessions`); err != nil {
		return fmt.Errorf("end sessions: %w", err)
	}
	for _, t := range tables {
		if _, err := tx.ExecContext(ctx, `DELETE FROM main."`+t.name+`"`); err != nil {
			return fmt.Errorf("clear %s: %w", t.name, err)
		}
		cols := `"` + strings.Join(t.columns, `", "`) + `"`
		if t.virtual {
			cols = "rowid, " + cols
		}
		stmt := fmt.Sprintf(`INSERT INTO main."%s" (%s) SELECT %s FROM src."%s"`, t.name, cols, cols, t.name)
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("restore %s: %w", t.name, err)
		}
	}
	rows, err := tx.QueryContext(ctx, `PRAGMA main.foreign_key_check`)
	if err != nil {
		return fmt.Errorf("check foreign keys: %w", err)
	}
	broken := rows.Next()
	rows.Close()
	if broken {
		return problem("The export is damaged: its database refers to rows that are missing.")
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit restore: %w", err)
	}
	return nil
}

type table struct {
	name    string
	columns []string
	virtual bool
}

// copiedTables lists the tables whose content is restored: all but the
// migration record (the copy was migrated to the same state), sessions,
// SQLite's own tables and the internal tables of the full-text index
// (filled through the index itself).
func copiedTables(ctx context.Context, conn *sql.Conn) ([]table, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name, sql FROM main.sqlite_master WHERE type = 'table' ORDER BY rowid`)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	type raw struct{ name, sql string }
	var all []raw
	for rows.Next() {
		var r raw
		var stmt sql.NullString
		if err := rows.Scan(&r.name, &stmt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("list tables: %w", err)
		}
		r.sql = stmt.String
		all = append(all, r)
	}
	rows.Close()
	var virtual []string
	for _, r := range all {
		if strings.HasPrefix(strings.ToUpper(r.sql), "CREATE VIRTUAL TABLE") {
			virtual = append(virtual, r.name)
		}
	}
	var tables, last []table
	for _, r := range all {
		if skippedTable(r.name, virtual) {
			continue
		}
		cols, err := columns(ctx, conn, r.name)
		if err != nil {
			return nil, err
		}
		t := table{name: r.name, columns: cols, virtual: strings.HasPrefix(strings.ToUpper(r.sql), "CREATE VIRTUAL TABLE")}
		if r.name == "blobs" {
			last = append(last, t)
			continue
		}
		tables = append(tables, t)
	}
	return append(tables, last...), nil
}

func skippedTable(name string, virtual []string) bool {
	switch {
	case strings.HasPrefix(name, "sqlite_"), name == "schema_migrations", name == "sessions":
		return true
	}
	for _, v := range virtual {
		if strings.HasPrefix(name, v+"_") {
			return true
		}
	}
	return false
}

func columns(ctx context.Context, conn *sql.Conn, name string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, 'main')`, name)
	if err != nil {
		return nil, fmt.Errorf("columns of %s: %w", name, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, fmt.Errorf("columns of %s: %w", name, err)
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}
