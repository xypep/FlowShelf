// Package storage keeps file contents on disk, addressed by their SHA-256
// ("content-addressed"). Identical content is stored once, however often it
// is uploaded. The database knows every stored content and how many things
// point to it; content nothing points to is removed after a grace period.
//
// Layout under the data directory:
//
//	blobs/ab/abcdef…   the content whose hash starts with "ab"
//	tmp/               content on its way in
//
// Nothing here loads a file into memory: content is streamed and hashed
// while it is written.
package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/xypep/flowshelf/internal/store"
)

// Grace is how long content stays although nothing points to it. It covers
// the time between storing a file and attaching it to an entry, and gives
// a mistaken deletion a day to be noticed.
const Grace = 24 * time.Hour

// Errors of the store.
var (
	// ErrNotFound means there is no content with that hash.
	ErrNotFound = errors.New("storage: content not found")
	// ErrNotReferenced means a reference was released that was never taken.
	ErrNotReferenced = errors.New("storage: content has no reference to release")
	// ErrOutsideTemp means Import was handed a file that is not in TempDir.
	ErrOutsideTemp = errors.New("storage: file is not inside the temporary directory")
)

const (
	blobsDir = "blobs"
	tempDir  = "tmp"
	dirMode  = 0o750
	fileMode = 0o640
	// copyBuffer is the only memory a transfer needs, whatever the file size.
	copyBuffer = 256 << 10
	// cleanupBatch bounds how many rows one cleanup step holds in memory.
	cleanupBatch = 500
)

// Blob identifies stored content.
type Blob struct {
	// Hash is the lowercase hex SHA-256 of the content.
	Hash string
	Size int64
}

// Store is the content store of one data directory.
type Store struct {
	root string
	db   *sql.DB
	q    *store.Queries
	now  func() time.Time

	// mu makes "file in place + row written" and "row deleted + file
	// removed" exclude each other, so a cleanup never removes content that
	// is being delivered again at the same moment.
	mu sync.Mutex
}

// New returns the store below dataDir. Directories are created on first use.
func New(dataDir string, conn *sql.DB) *Store {
	return &Store{root: dataDir, db: conn, q: store.New(conn), now: time.Now}
}

// TempDir is where content on its way in is written. It is on the same
// file system as the stored content, so moving a finished file into place
// is a rename, not a copy. The directory exists when TempDir returns
// without error.
func (s *Store) TempDir() (string, error) {
	dir := filepath.Join(s.root, tempDir)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return "", fmt.Errorf("create temporary directory: %w", err)
	}
	return dir, nil
}

// ValidHash reports whether hash is a lowercase hex SHA-256.
func ValidHash(hash string) bool {
	if len(hash) != sha256.Size*2 {
		return false
	}
	for _, c := range hash {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// path is where the content with a (valid) hash lives.
func (s *Store) path(hash string) string {
	return filepath.Join(s.root, blobsDir, hash[:2], hash)
}

// Put stores the content read from r and returns its identity. Content
// that is already stored is not written a second time. The new content has
// no reference yet: take one with Ref in the transaction that records what
// points to it, within the grace period.
func (s *Store) Put(ctx context.Context, r io.Reader) (Blob, error) {
	dir, err := s.TempDir()
	if err != nil {
		return Blob{}, err
	}
	tmp, err := os.CreateTemp(dir, "put-*")
	if err != nil {
		return Blob{}, fmt.Errorf("create temporary file: %w", err)
	}
	// On every path that does not move the file into place it is removed.
	defer os.Remove(tmp.Name())

	hasher := sha256.New()
	size, err := io.CopyBuffer(io.MultiWriter(tmp, hasher), &contextReader{ctx: ctx, r: r}, make([]byte, copyBuffer))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Blob{}, fmt.Errorf("write content: %w", err)
	}
	blob := Blob{Hash: hex.EncodeToString(hasher.Sum(nil)), Size: size}
	return blob, s.commit(ctx, tmp.Name(), blob)
}

// Import stores a finished file from TempDir and returns its identity. The
// file is hashed by streaming it once; afterwards it is gone from TempDir,
// moved into the store or removed as a duplicate.
func (s *Store) Import(ctx context.Context, tempPath string) (Blob, error) {
	if err := s.insideTemp(tempPath); err != nil {
		return Blob{}, err
	}
	blob, err := hashFile(ctx, tempPath)
	if err != nil {
		return Blob{}, err
	}
	return blob, s.take(ctx, tempPath, blob)
}

// Adopt stores a finished file from TempDir whose hash the caller already
// computed while writing it (an upload that arrived in pieces), so the
// file is not read a second time. The size is checked against the file;
// the hash is trusted. Afterwards the file is gone from TempDir.
func (s *Store) Adopt(ctx context.Context, tempPath string, blob Blob) error {
	if err := s.insideTemp(tempPath); err != nil {
		return err
	}
	if !ValidHash(blob.Hash) {
		return fmt.Errorf("adopt %s: not a SHA-256 hash", filepath.Base(tempPath))
	}
	info, err := os.Stat(tempPath)
	if err != nil {
		return fmt.Errorf("inspect file to store: %w", err)
	}
	if info.Size() != blob.Size {
		return fmt.Errorf("adopt %s: file holds %d bytes, expected %d", filepath.Base(tempPath), info.Size(), blob.Size)
	}
	return s.take(ctx, tempPath, blob)
}

func (s *Store) insideTemp(path string) error {
	dir, err := s.TempDir()
	if err != nil {
		return err
	}
	if filepath.Dir(filepath.Clean(path)) != filepath.Clean(dir) {
		return ErrOutsideTemp
	}
	return nil
}

// take commits a temporary file and makes sure it is gone from TempDir:
// a duplicate was not moved.
func (s *Store) take(ctx context.Context, tempPath string, blob Blob) error {
	if err := s.commit(ctx, tempPath, blob); err != nil {
		return err
	}
	if err := os.Remove(tempPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove stored file from the temporary directory: %w", err)
	}
	return nil
}

func hashFile(ctx context.Context, path string) (Blob, error) {
	f, err := os.Open(path)
	if err != nil {
		return Blob{}, fmt.Errorf("open file to store: %w", err)
	}
	defer f.Close()
	hasher := sha256.New()
	size, err := io.CopyBuffer(hasher, &contextReader{ctx: ctx, r: f}, make([]byte, copyBuffer))
	if err != nil {
		return Blob{}, fmt.Errorf("hash file to store: %w", err)
	}
	return Blob{Hash: hex.EncodeToString(hasher.Sum(nil)), Size: size}, nil
}

// commit moves a finished temporary file into place, unless the content is
// already there, and records it.
func (s *Store) commit(ctx context.Context, tempPath string, blob Blob) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	target := s.path(blob.Hash)
	if _, err := os.Stat(target); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(target), dirMode); err != nil {
			return fmt.Errorf("create content directory: %w", err)
		}
		if err := os.Chmod(tempPath, fileMode); err != nil {
			return fmt.Errorf("set content permissions: %w", err)
		}
		if err := os.Rename(tempPath, target); err != nil {
			return fmt.Errorf("move content into place: %w", err)
		}
		syncDir(filepath.Dir(target))
	} else if err != nil {
		return fmt.Errorf("look for stored content: %w", err)
	}
	err := s.q.PutBlob(ctx, store.PutBlobParams{Hash: blob.Hash, Size: blob.Size, Now: s.now().Unix()})
	if err != nil {
		// The file stays; without a row it is removed after the grace period.
		return fmt.Errorf("record content %s: %w", blob.Hash, err)
	}
	return nil
}

// syncDir makes a rename durable. Not every file system supports syncing a
// directory, so a failure is not an error.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// Open returns the stored content for reading. The caller closes the file.
func (s *Store) Open(hash string) (*os.File, error) {
	if !ValidHash(hash) {
		return nil, ErrNotFound
	}
	f, err := os.Open(s.path(hash))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open content %s: %w", hash, err)
	}
	return f, nil
}

// Path returns where stored content lies on disk, for programs that read
// it themselves (the image converter). The file must not be changed.
func (s *Store) Path(hash string) (string, error) {
	if !ValidHash(hash) {
		return "", ErrNotFound
	}
	path := s.path(hash)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("find stored content: %w", err)
	}
	return path, nil
}

// Stat returns what the database knows about stored content.
func (s *Store) Stat(ctx context.Context, hash string) (store.Blob, error) {
	blob, err := s.q.GetBlob(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Blob{}, ErrNotFound
	}
	if err != nil {
		return store.Blob{}, fmt.Errorf("load content %s: %w", hash, err)
	}
	return blob, nil
}

// Ref counts one more thing pointing to the content. Call it with the
// queries of the transaction that stores the pointing row, so both happen
// or neither does.
func Ref(ctx context.Context, q *store.Queries, hash string) error {
	n, err := q.RefBlob(ctx, hash)
	if err != nil {
		return fmt.Errorf("reference content %s: %w", hash, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Unref counts one thing less pointing to the content. With the last
// reference gone the content stays for the grace period and is then
// removed by Cleanup.
func Unref(ctx context.Context, q *store.Queries, hash string, now time.Time) error {
	stamp := now.Unix()
	n, err := q.UnrefBlob(ctx, store.UnrefBlobParams{Hash: hash, Now: &stamp})
	if err != nil {
		return fmt.Errorf("release content %s: %w", hash, err)
	}
	if n == 1 {
		return nil
	}
	exists, err := q.BlobExists(ctx, hash)
	if err != nil {
		return fmt.Errorf("release content %s: %w", hash, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	return ErrNotReferenced
}

// Totals is the size of the store.
type Totals struct {
	Blobs int64
	Bytes int64
}

// Totals counts the stored contents and their bytes. Content shared by
// several files counts once: this is what the disk holds.
func (s *Store) Totals(ctx context.Context) (Totals, error) {
	row, err := s.q.BlobTotals(ctx)
	if err != nil {
		return Totals{}, fmt.Errorf("sum up stored content: %w", err)
	}
	return Totals{Blobs: row.Blobs, Bytes: row.Bytes}, nil
}

// Report says what a cleanup removed.
type Report struct {
	// Blobs and Bytes: content nothing pointed to any more.
	Blobs int
	Bytes int64
	// Strays: files in the store the database does not know (left by a crash).
	Strays int
	// Temp: abandoned files in the temporary directory.
	Temp int
}

// Any reports whether the cleanup removed anything.
func (r Report) Any() bool { return r.Blobs+r.Strays+r.Temp > 0 }

// Cleanup removes what nothing needs any more, each only after the grace
// period: unreferenced content, files without a database row and
// abandoned temporary files. Problems with single files do not stop the
// run; they are returned joined together.
func (s *Store) Cleanup(ctx context.Context, grace time.Duration) (Report, error) {
	cutoff := s.now().Add(-grace)
	var report Report
	var problems []error
	if err := s.removeExpired(ctx, cutoff, &report); err != nil {
		problems = append(problems, err)
	}
	if err := s.removeStrays(ctx, cutoff, &report); err != nil {
		problems = append(problems, err)
	}
	if err := s.removeOldTemp(cutoff, &report); err != nil {
		problems = append(problems, err)
	}
	return report, errors.Join(problems...)
}

// removeExpired deletes content whose last reference went longer ago than
// the grace period.
func (s *Store) removeExpired(ctx context.Context, cutoff time.Time, report *Report) error {
	stamp := cutoff.Unix()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		expired, err := s.q.ListExpiredBlobs(ctx, store.ListExpiredBlobsParams{Cutoff: &stamp, MaxRows: cleanupBatch})
		if err != nil {
			return fmt.Errorf("list unreferenced content: %w", err)
		}
		removed := 0
		for _, blob := range expired {
			ok, err := s.removeOne(ctx, blob.Hash, stamp)
			if err != nil {
				return err
			}
			if ok {
				removed++
				report.Blobs++
				report.Bytes += blob.Size
			}
		}
		// Less than a full batch, or a batch that only held content which
		// was picked up again in the meantime: nothing more to do now.
		if len(expired) < cleanupBatch || removed == 0 {
			return nil
		}
	}
}

// removeOne deletes the row first and the file second: a crash in between
// leaves a file without a row, which the stray sweep removes later. The
// other order could leave a row pointing to nothing.
func (s *Store) removeOne(ctx context.Context, hash string, cutoff int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.q.DeleteExpiredBlob(ctx, store.DeleteExpiredBlobParams{Hash: hash, Cutoff: &cutoff})
	if err != nil {
		return false, fmt.Errorf("forget content %s: %w", hash, err)
	}
	if n == 0 {
		return false, nil // referenced or delivered again since it was listed
	}
	if err := os.Remove(s.path(hash)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, fmt.Errorf("remove content %s: %w", hash, err)
	}
	return true, nil
}

// removeStrays deletes files in the store that have no row and are older
// than the grace period.
func (s *Store) removeStrays(ctx context.Context, cutoff time.Time, report *Report) error {
	root := filepath.Join(s.root, blobsDir)
	var problems []error
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // nothing stored yet, or removed while walking
			}
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if entry.IsDir() {
			return nil
		}
		removed, err := s.removeStray(ctx, path, entry, cutoff)
		if err != nil {
			problems = append(problems, err)
		}
		if removed {
			report.Strays++
		}
		return nil
	})
	if err != nil {
		problems = append(problems, fmt.Errorf("walk the content store: %w", err))
	}
	return errors.Join(problems...)
}

func (s *Store) removeStray(ctx context.Context, path string, entry fs.DirEntry, cutoff time.Time) (bool, error) {
	info, err := entry.Info()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("inspect %s: %w", path, err)
	}
	if info.ModTime().After(cutoff) {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := entry.Name()
	if ValidHash(name) && strings.HasPrefix(name, filepath.Base(filepath.Dir(path))) {
		known, err := s.q.BlobExists(ctx, name)
		if err != nil {
			return false, fmt.Errorf("look up content %s: %w", name, err)
		}
		if known != 0 {
			return false, nil
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("remove stray file %s: %w", path, err)
	}
	return true, nil
}

// removeOldTemp deletes temporary files nobody has written to for longer
// than the grace period: what a crash or a broken connection left behind.
func (s *Store) removeOldTemp(cutoff time.Time, report *Report) error {
	dir := filepath.Join(s.root, tempDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list temporary files: %w", err)
	}
	var problems []error
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || entry.IsDir() || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, fmt.Errorf("remove temporary file %s: %w", entry.Name(), err))
			continue
		}
		report.Temp++
	}
	return errors.Join(problems...)
}

// contextReader stops a long copy when the request behind it is cancelled.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
