// Package backup makes the automatic backups of an instance: a consistent
// copy of the database (SQLite's VACUUM INTO, taken while the server runs)
// and an index of the stored files it refers to, in a folder of its own
// under DATA_DIR/backups.
//
// The files themselves are not copied: they are content-addressed and
// never change, and the store keeps every file a kept backup needs (the
// table backup_files, rebuilt from the indexes here). A backup therefore
// protects against a damaged database and against mistakes – deleted
// entries, a bad import – while the data directory is in place. For a
// copy that survives the loss of the disk, copy the whole data directory
// elsewhere or download the instance export.
package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/transfer"
	"github.com/xypep/flowshelf/internal/version"
)

const (
	// DirName is the folder of the backups inside the data directory.
	DirName = "backups"
	// Format names what backup.json describes.
	Format = "flowshelf-backup"
	// FormatVersion is the version of the layout of a backup folder.
	FormatVersion = 1

	infoName     = "backup.json"
	indexName    = "files.json"
	databaseName = "database.sqlite"
	partial      = ".partial"
	nameLayout   = "20060102-150405"
	// retryAfter is when a backup that failed is tried again.
	retryAfter = time.Hour
)

// Reasons a backup was made.
const (
	Scheduled     = "scheduled"
	Manual        = "manual"
	BeforeRestore = "before restore"
)

// validName is the shape of a backup's folder name; nothing else is read.
var validName = regexp.MustCompile(`^\d{8}-\d{6}(-\d+)?$`)

// ErrNotFound is returned for a backup that does not exist.
var ErrNotFound = errors.New("no such backup")

// Info is the description of a backup (backup.json).
type Info struct {
	Format    string         `json:"format"`
	Version   int            `json:"version"`
	CreatedAt time.Time      `json:"created_at"`
	App       string         `json:"app"`
	Schema    int            `json:"schema"`
	Reason    string         `json:"reason"`
	Counts    map[string]int `json:"counts"`
	// Files and FileBytes describe the stored files the backup needs.
	Files     int   `json:"files"`
	FileBytes int64 `json:"file_bytes"`
}

// Backup is one backup on disk.
type Backup struct {
	Name string
	Info Info
	// DatabaseBytes is the size of the database copy.
	DatabaseBytes int64
}

// Service makes, lists, prunes and restores backups.
type Service struct {
	conn     *sql.DB
	q        *store.Queries
	files    *storage.Store
	instance *transfer.Instance
	dir      string
	keep     int
	interval time.Duration
	now      func() time.Time
	// mu lets one backup or restore run at a time.
	mu sync.Mutex
}

// New creates the service. keep is how many backups are kept, interval
// the time between automatic ones (0: none).
func New(dataDir string, conn *sql.DB, files *storage.Store, instance *transfer.Instance, keep int, interval time.Duration) *Service {
	if keep < 1 {
		keep = 1
	}
	return &Service{
		conn: conn, q: store.New(conn), files: files, instance: instance,
		dir: filepath.Join(dataDir, DirName), keep: keep, interval: interval, now: time.Now,
	}
}

// Interval is the time between automatic backups; 0 when they are off.
func (s *Service) Interval() time.Duration { return s.interval }

// Folder is where the backups are.
func (s *Service) Folder() string { return s.dir }

// Keep is how many backups are kept.
func (s *Service) Keep() int { return s.keep }

// Create makes a backup now, removes the oldest beyond the number to keep
// and updates which stored files must stay.
func (s *Service) Create(ctx context.Context, reason string) (Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.create(ctx, reason)
}

func (s *Service) create(ctx context.Context, reason string) (Backup, error) {
	snap, err := s.instance.Copy(ctx)
	if err != nil {
		return Backup{}, fmt.Errorf("copy database: %w", err)
	}
	defer snap.Close()
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return Backup{}, fmt.Errorf("create backup folder: %w", err)
	}
	created := s.now().UTC().Truncate(time.Second)
	name := s.freeName(created)
	work := filepath.Join(s.dir, "."+name+partial)
	if err := os.Mkdir(work, 0o750); err != nil {
		return Backup{}, fmt.Errorf("create backup folder: %w", err)
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(work)
		}
	}()
	if err := moveFile(snap.DatabasePath(), filepath.Join(work, databaseName)); err != nil {
		return Backup{}, err
	}
	index := snap.Files()
	info := Info{
		Format: Format, Version: FormatVersion, CreatedAt: created, App: version.Version,
		Schema: snap.Manifest.Schema, Reason: reason, Counts: snap.Manifest.Counts, Files: len(index),
	}
	for _, f := range index {
		info.FileBytes += f.Size
	}
	if err := writeJSON(filepath.Join(work, indexName), index); err != nil {
		return Backup{}, err
	}
	if err := writeJSON(filepath.Join(work, infoName), info); err != nil {
		return Backup{}, err
	}
	// The folder appears complete or not at all.
	if err := os.Rename(work, filepath.Join(s.dir, name)); err != nil {
		return Backup{}, fmt.Errorf("finish backup: %w", err)
	}
	done = true
	b, err := s.read(name)
	if err != nil {
		return Backup{}, err
	}
	if err := s.prune(); err != nil {
		return b, err
	}
	return b, s.protect(ctx)
}

// freeName is the folder name for a backup made at t: its time in UTC,
// numbered when a backup of the same second exists.
func (s *Service) freeName(t time.Time) string {
	base := t.UTC().Format(nameLayout)
	name := base
	for n := 2; ; n++ {
		if _, err := os.Stat(filepath.Join(s.dir, name)); errors.Is(err, fs.ErrNotExist) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
}

// List returns the backups, newest first. Folders that are not complete
// backups are left out.
func (s *Service) List() ([]Backup, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}
	var out []Backup
	for _, e := range entries {
		if !e.IsDir() || !validName.MatchString(e.Name()) {
			continue
		}
		b, err := s.read(e.Name())
		if err != nil {
			continue
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Info.CreatedAt.Equal(out[j].Info.CreatedAt) {
			return out[i].Info.CreatedAt.After(out[j].Info.CreatedAt)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

// Get returns one backup by name.
func (s *Service) Get(name string) (Backup, error) {
	if !validName.MatchString(name) {
		return Backup{}, ErrNotFound
	}
	b, err := s.read(name)
	if errors.Is(err, fs.ErrNotExist) {
		return Backup{}, ErrNotFound
	}
	return b, err
}

func (s *Service) read(name string) (Backup, error) {
	folder := filepath.Join(s.dir, name)
	b := Backup{Name: name}
	if err := readJSON(filepath.Join(folder, infoName), &b.Info); err != nil {
		return Backup{}, err
	}
	if b.Info.Format != Format {
		return Backup{}, fmt.Errorf("%s: not a FlowShelf backup", name)
	}
	st, err := os.Stat(filepath.Join(folder, databaseName))
	if err != nil {
		return Backup{}, err
	}
	b.DatabaseBytes = st.Size()
	return b, nil
}

func (s *Service) index(name string) ([]transfer.StoredFile, error) {
	var files []transfer.StoredFile
	if err := readJSON(filepath.Join(s.dir, name, indexName), &files); err != nil {
		return nil, fmt.Errorf("read file index of %s: %w", name, err)
	}
	return files, nil
}

// prune removes the oldest backups beyond the number to keep, and folders
// of backups that never finished.
func (s *Service) prune() error {
	list, err := s.List()
	if err != nil {
		return err
	}
	var problems []error
	for i := s.keep; i < len(list); i++ {
		if err := os.RemoveAll(filepath.Join(s.dir, list[i].Name)); err != nil {
			problems = append(problems, fmt.Errorf("remove backup %s: %w", list[i].Name, err))
		}
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.IsDir() && filepath.Ext(e.Name()) == partial &&
			s.now().Sub(info.ModTime()) > retryAfter {
			os.RemoveAll(filepath.Join(s.dir, e.Name()))
		}
	}
	return errors.Join(problems...)
}

// Protect rebuilds the list of stored files the kept backups need, from
// their indexes on disk. Run it at start: a restored database or a backup
// folder removed by hand leaves the list out of date.
func (s *Service) Protect(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.protect(ctx)
}

func (s *Service) protect(ctx context.Context) error {
	list, err := s.List()
	if err != nil {
		return err
	}
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	if err := q.ClearBackupFiles(ctx); err != nil {
		return fmt.Errorf("clear backup files: %w", err)
	}
	for _, b := range list {
		files, err := s.index(b.Name)
		if err != nil {
			return err
		}
		for _, f := range files {
			if err := q.AddBackupFile(ctx, f.Hash); err != nil {
				return fmt.Errorf("note backup file: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit backup files: %w", err)
	}
	return nil
}

// Due is when the next automatic backup is due: an interval after the
// newest backup, or now when there is none. Zero when backups are off.
func (s *Service) Due() (time.Time, error) {
	if s.interval <= 0 {
		return time.Time{}, nil
	}
	list, err := s.List()
	if err != nil {
		return time.Time{}, err
	}
	if len(list) == 0 {
		return s.now(), nil
	}
	return list[0].Info.CreatedAt.Add(s.interval), nil
}

// Run makes the automatic backups until ctx ends. The server does not run
// around the clock: a backup that was due while it was stopped is made
// right after the start. tick is the longest wait between two looks at
// the clock.
func (s *Service) Run(ctx context.Context, log *slog.Logger, tick time.Duration) {
	if s.interval <= 0 {
		return
	}
	var retry time.Time
	for {
		due, err := s.Due()
		if err != nil {
			log.Error("plan backup", "error", err)
			due = s.now().Add(retryAfter)
		}
		if retry.After(due) {
			due = retry
		}
		// A new instance has nothing to keep until its first account exists;
		// a backup of it would only open the setup page again when restored.
		if empty, err := s.empty(ctx); err != nil || empty {
			if err != nil {
				log.Error("plan backup", "error", err)
			}
			due = s.now().Add(tick)
		}
		if wait := due.Sub(s.now()); wait > 0 {
			if wait > tick {
				wait = tick
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		b, err := s.Create(ctx, Scheduled)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			log.Error("backup failed", "error", err)
			retry = s.now().Add(retryAfter)
		default:
			log.Info("backup made", "name", b.Name, "files", b.Info.Files, "database_bytes", b.DatabaseBytes)
			retry = time.Time{}
		}
	}
}

// empty reports whether the instance has no accounts yet.
func (s *Service) empty(ctx context.Context) (bool, error) {
	var accounts int
	if err := s.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&accounts); err != nil {
		return false, fmt.Errorf("count accounts: %w", err)
	}
	return accounts == 0, nil
}

// ErrNoAccounts is returned for a backup without accounts: restored, it
// would leave the instance open to whoever does the setup first.
var ErrNoAccounts = errors.New("the backup has no accounts; restoring it would open the setup page to anyone")

// ErrMissingFiles is returned when a backup needs stored files that are
// not in the store any more.
type ErrMissingFiles struct{ Count int }

func (e ErrMissingFiles) Error() string {
	return fmt.Sprintf("%d stored files the backup needs are missing from the data directory", e.Count)
}

// Restore puts the database back to the state of a backup. Every stored
// file the backup needs must still be there with its size; that is checked
// before anything changes. Then a backup of the current state is made
// ("before restore"), so a restore can be undone, and everyone is signed
// out. Run it with the server stopped: a running server keeps state in
// memory that no longer fits.
func (s *Service) Restore(ctx context.Context, name string) (before Backup, restored Backup, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	restored, err = s.Get(name)
	if err != nil {
		return Backup{}, Backup{}, err
	}
	if restored.Info.Counts["accounts"] == 0 {
		return Backup{}, Backup{}, ErrNoAccounts
	}
	index, err := s.index(name)
	if err != nil {
		return Backup{}, Backup{}, err
	}
	missing := 0
	for _, f := range index {
		if !s.has(f) {
			missing++
		}
	}
	if missing > 0 {
		return Backup{}, Backup{}, ErrMissingFiles{Count: missing}
	}
	// The backup to restore must survive the pruning after the safety backup.
	keep := s.keep
	s.keep++
	before, err = s.create(ctx, BeforeRestore)
	s.keep = keep
	if err != nil {
		return Backup{}, Backup{}, fmt.Errorf("back up the current state: %w", err)
	}
	// The database may name files its index does not (a hand-made change):
	// checked again, file by file, before the tables are replaced.
	err = s.instance.RestoreDatabase(ctx, filepath.Join(s.dir, name, databaseName), func(f transfer.StoredFile) error {
		if !s.has(f) {
			return ErrMissingFiles{Count: 1}
		}
		return nil
	})
	if err != nil {
		return before, Backup{}, err
	}
	if err := s.prune(); err != nil {
		return before, restored, err
	}
	return before, restored, s.protect(ctx)
}

// has reports whether the store holds a file with the given size.
func (s *Service) has(f transfer.StoredFile) bool {
	path, err := s.files.Path(f.Hash)
	if err != nil {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Size() == f.Size
}

func moveFile(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	// Another file system: copy, then remove.
	in, err := os.Open(from)
	if err != nil {
		return fmt.Errorf("open database copy: %w", err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return fmt.Errorf("create database file: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy database: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("copy database: %w", err)
	}
	return os.Remove(from)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o640); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
