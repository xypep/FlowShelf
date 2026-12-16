// Package uploads receives files in pieces. An upload is created with its
// total size, filled by appending data at the current offset and can be
// continued after any interruption: the server remembers how much has
// arrived. A finished upload is stored in the content store and waits,
// "staged", until an entry form attaches it as a file of an entry.
//
// Nothing here holds a file in memory: data goes through a fixed buffer
// to disk and is hashed on the way, and the state of the hash is saved
// with the progress, so not even a resumed upload is read a second time.
package uploads

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/db"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/store"
)

// Limits.
const (
	// IdleTimeout is how long an upload may rest, unfinished or staged,
	// before it is removed. It matches the grace period of the store.
	IdleTimeout = storage.Grace
	// MaxOpen caps the uploads of one member that are not attached yet.
	MaxOpen = 100
	// FilenameMaxLen is counted in characters.
	FilenameMaxLen = 200

	// checkpointEvery bounds how much a crash in the middle of a long
	// request can lose.
	checkpointEvery = 32 << 20
	bufferSize      = 256 << 10
	filePrefix      = "upload-"
	cleanupBatch    = 200
)

// Errors of the service.
var (
	// ErrNotFound covers unknown uploads and uploads of someone else.
	ErrNotFound = errors.New("uploads: upload not found")
	// ErrForbidden means the subject may not upload at all.
	ErrForbidden = errors.New("uploads: not allowed to upload")
	// ErrTooLarge means the declared size exceeds the limit.
	ErrTooLarge = errors.New("uploads: file is larger than allowed")
	// ErrInvalidSize means the declared size is negative.
	ErrInvalidSize = errors.New("uploads: invalid file size")
	// ErrTooManyOpen means the member has too many unattached uploads.
	ErrTooManyOpen = errors.New("uploads: too many unfinished uploads")
	// ErrOffsetMismatch means data was sent for another position than the
	// one the upload has reached. The client asks for the offset and resumes.
	ErrOffsetMismatch = errors.New("uploads: data does not continue where the upload stopped")
	// ErrBusy means another request is writing to the upload right now.
	ErrBusy = errors.New("uploads: upload is being written by another request")
	// ErrTooMuchData means more bytes were sent than the declared size.
	ErrTooMuchData = errors.New("uploads: more data than the declared size")
	// ErrInterrupted means the data stream broke off. What arrived is kept.
	ErrInterrupted = errors.New("uploads: data stream was interrupted")
)

// Kinds of uploads: a file of an entry, or a picture that is shown on
// its page.
const (
	KindFile  = "file"
	KindImage = "image"
)

// Upload is the state of one upload.
type Upload struct {
	ID       string
	OwnerID  int64
	Kind     string
	Filename string
	// Size is the declared total, Received how much of it has arrived.
	Size     int64
	Received int64
	// Complete uploads are stored and wait to be attached to an entry.
	Complete    bool
	ContentType string
	BlobHash    string
	// Expires is when the upload is removed unless something happens to it.
	Expires time.Time
}

func fromRow(row store.Upload) Upload {
	u := Upload{
		ID: row.ID, OwnerID: row.OwnerID, Kind: row.Kind, Filename: row.Filename, Size: row.Size, Received: row.Received,
		ContentType: row.ContentType, Expires: time.Unix(row.UpdatedAt, 0).Add(IdleTimeout),
	}
	if row.BlobHash != nil {
		u.Complete, u.BlobHash = true, *row.BlobHash
	}
	return u
}

// Service receives uploads.
type Service struct {
	db    *sql.DB
	q     *store.Queries
	files *storage.Store
	// maxBytes is the instance-wide size limit of one file.
	maxBytes int64
	now      func() time.Time
	// pictures checks picture uploads (see AcceptPictures).
	pictures Pictures

	// writing holds the uploads a request is appending to.
	mu      sync.Mutex
	writing map[string]bool
}

// NewService returns a Service that stores finished uploads in files and
// accepts files up to maxBytes.
func NewService(conn *sql.DB, files *storage.Store, maxBytes int64) *Service {
	return &Service{db: conn, q: store.New(conn), files: files, maxBytes: maxBytes, now: time.Now, writing: map[string]bool{}}
}

// MaxBytes is the size limit of one file.
func (s *Service) MaxBytes() int64 { return s.maxBytes }

// CleanFilename turns what a client calls a file into a safe display and
// download name: no path, no control characters, limited length. An empty
// result becomes "file".
func CleanFilename(name string) string {
	// Browsers send the bare name; anything else is cut at the last separator.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsSpace(r):
			return ' '
		case strings.ContainsRune(`<>:"|?*`, r): // not allowed in file names on Windows
			return '_'
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	name = strings.TrimLeft(name, ". ") // no hidden files, no "." or ".."
	name = strings.TrimRight(name, ". ")
	if utf8.RuneCountInString(name) > FilenameMaxLen {
		name = shorten(name)
	}
	if name == "" {
		return "file"
	}
	return name
}

// shorten cuts a name to FilenameMaxLen characters and keeps its extension.
func shorten(name string) string {
	ext := filepath.Ext(name)
	if utf8.RuneCountInString(ext) > 20 {
		ext = ""
	}
	stem := []rune(strings.TrimSuffix(name, ext))
	keep := FilenameMaxLen - utf8.RuneCountInString(ext)
	return strings.TrimRight(string(stem[:keep]), ". ") + ext
}

// Create starts an upload of size bytes that is not meant for a particular
// category yet: the instance-wide rules apply.
func (s *Service) Create(ctx context.Context, subject authz.Subject, filename string, size int64) (Upload, error) {
	return s.CreateIn(ctx, subject, 0, filename, size)
}

// CreateIn starts an upload of size bytes for an entry in the given
// category (0 = not known yet). The file must fit the rules of that place
// (type, size) and the member's storage quota; a broken rule is reported as
// a *RuleError. A file of size 0 is complete at once.
func (s *Service) CreateIn(ctx context.Context, subject authz.Subject, categoryID int64, filename string, size int64) (Upload, error) {
	return s.create(ctx, subject, KindFile, filename, size, func(q *store.Queries) (limits.Rules, error) {
		return s.rulesFor(ctx, q, subject, categoryID)
	})
}

// create starts an upload of one kind. rules resolves, inside the
// transaction, what the file has to fit.
func (s *Service) create(ctx context.Context, subject authz.Subject, kind, filename string, size int64, rules func(q *store.Queries) (limits.Rules, error)) (Upload, error) {
	if !authz.Can(subject, authz.CreateEntry) {
		return Upload{}, ErrForbidden
	}
	if size < 0 {
		return Upload{}, ErrInvalidSize
	}
	id, err := newID()
	if err != nil {
		return Upload{}, err
	}
	name := CleanFilename(filename)
	// Checks and insert share one transaction: two uploads started at the
	// same moment cannot both take the last free space of a quota.
	err = db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		place, err := rules(q)
		if err != nil {
			return err
		}
		if err := Check(place, name, size); err != nil {
			return err
		}
		open, err := q.CountOpenUploads(ctx, subject.UserID)
		if err != nil {
			return fmt.Errorf("count uploads: %w", err)
		}
		if open >= MaxOpen {
			return ErrTooManyOpen
		}
		if err := CheckQuota(ctx, q, subject.UserID, size); err != nil {
			return err
		}
		err = q.CreateUpload(ctx, store.CreateUploadParams{
			ID: id, OwnerID: subject.UserID, Kind: kind, Filename: name, Size: size, Now: s.now().Unix(),
		})
		if err != nil {
			return fmt.Errorf("create upload: %w", err)
		}
		return nil
	})
	if err != nil {
		return Upload{}, err
	}
	if size == 0 {
		return s.Append(ctx, subject, id, 0, strings.NewReader(""))
	}
	return s.Get(ctx, subject, id)
}

func newID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("create upload id: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// ValidID reports whether id has the form of an upload ID.
func ValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Get returns the state of an upload of the subject.
func (s *Service) Get(ctx context.Context, subject authz.Subject, id string) (Upload, error) {
	row, err := Own(ctx, s.q, subject, id)
	if err != nil {
		return Upload{}, err
	}
	return fromRow(row), nil
}

// Own loads an upload the subject may use. Someone else's upload is
// answered like a missing one.
func Own(ctx context.Context, q *store.Queries, subject authz.Subject, id string) (store.Upload, error) {
	if !ValidID(id) {
		return store.Upload{}, ErrNotFound
	}
	row, err := q.GetUpload(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Upload{}, ErrNotFound
	}
	if err != nil {
		return store.Upload{}, fmt.Errorf("load upload: %w", err)
	}
	if !authz.CanOn(subject, authz.UseUpload, row.OwnerID) {
		return store.Upload{}, ErrNotFound
	}
	return row, nil
}

// lock reserves an upload for one writing request.
func (s *Service) lock(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writing[id] {
		return false
	}
	s.writing[id] = true
	return true
}

func (s *Service) unlock(id string) {
	s.mu.Lock()
	delete(s.writing, id)
	s.mu.Unlock()
}

func (s *Service) partPath(id string) (string, error) {
	dir, err := s.files.TempDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filePrefix+id), nil
}

// Append writes data to an upload, starting at offset, which must be the
// number of bytes the upload has received so far. It returns the new
// state. When the stream breaks off, what arrived is kept and the error is
// ErrInterrupted: the client asks for the offset and continues from there.
func (s *Service) Append(ctx context.Context, subject authz.Subject, id string, offset int64, data io.Reader) (Upload, error) {
	row, err := Own(ctx, s.q, subject, id)
	if err != nil {
		return Upload{}, err
	}
	if !s.lock(id) {
		return Upload{}, ErrBusy
	}
	defer s.unlock(id)
	// Read again under the lock: another request may just have finished.
	if row, err = Own(ctx, s.q, subject, id); err != nil {
		return Upload{}, err
	}
	if offset != row.Received {
		return Upload{}, ErrOffsetMismatch
	}
	if row.BlobHash != nil {
		// Complete: there is nothing to add. A client that lost the answer
		// to its last piece lands here and learns that all is well.
		if extra, _ := io.CopyN(io.Discard, data, 1); extra > 0 {
			return Upload{}, ErrTooMuchData
		}
		return fromRow(row), nil
	}

	w, err := s.openPart(row)
	if errors.Is(err, errLostData) {
		// Nothing to continue from: the upload is gone, the client starts anew.
		if removeErr := s.remove(context.WithoutCancel(ctx), id); removeErr != nil {
			return Upload{}, removeErr
		}
		return Upload{}, ErrNotFound
	}
	if err != nil {
		return Upload{}, err
	}
	// Saving progress must not be cut short by the request that is ending.
	saveCtx := context.WithoutCancel(ctx)
	copyErr := w.copyFrom(saveCtx, s, data)
	closeErr := w.close(saveCtx, s)
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return Upload{}, copyErr
	}
	if w.received == row.Size {
		if err := s.complete(saveCtx, row, w); err != nil {
			return Upload{}, err
		}
	}
	return s.Get(saveCtx, subject, id)
}

// partWriter appends to the partial file of one upload and hashes along.
type partWriter struct {
	id       string
	size     int64
	file     *os.File
	hasher   hash.Hash
	received int64
	// saved is the progress the database knows.
	saved int64
}

// openPart opens the partial file at the position the database knows. A
// file that is longer (a crash after writing, before saving the progress)
// is cut back; a file that is shorter cannot be continued.
func (s *Service) openPart(row store.Upload) (*partWriter, error) {
	path, err := s.partPath(row.ID)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open upload file: %w", err)
	}
	w := &partWriter{id: row.ID, size: row.Size, file: file, hasher: sha256.New(), received: row.Received, saved: row.Received}
	if err := w.restore(row); err != nil {
		file.Close()
		return nil, err
	}
	return w, nil
}

func (w *partWriter) restore(row store.Upload) error {
	info, err := w.file.Stat()
	if err != nil {
		return fmt.Errorf("inspect upload file: %w", err)
	}
	if info.Size() < row.Received {
		return fmt.Errorf("upload %s: file holds %d bytes, %d were received: %w", row.ID, info.Size(), row.Received, errLostData)
	}
	if err := w.file.Truncate(row.Received); err != nil {
		return fmt.Errorf("cut upload file back: %w", err)
	}
	if _, err := w.file.Seek(row.Received, io.SeekStart); err != nil {
		return fmt.Errorf("position upload file: %w", err)
	}
	if row.Received == 0 {
		return nil
	}
	state, ok := w.hasher.(encoding.BinaryUnmarshaler)
	if !ok || state.UnmarshalBinary(row.HashState) != nil {
		return fmt.Errorf("upload %s: saved hash state is unusable: %w", row.ID, errLostData)
	}
	return nil
}

// errLostData marks an upload whose partial file no longer matches what
// the database knows. It cannot be continued; the client starts anew.
var errLostData = errors.New("partial data is lost")

// copyFrom streams data to the file through a fixed buffer.
func (w *partWriter) copyFrom(ctx context.Context, s *Service, data io.Reader) error {
	buf := make([]byte, bufferSize)
	for {
		n, readErr := data.Read(buf)
		if n > 0 {
			if w.received+int64(n) > w.size {
				return ErrTooMuchData
			}
			if _, err := w.file.Write(buf[:n]); err != nil {
				return fmt.Errorf("write upload data: %w", err)
			}
			w.hasher.Write(buf[:n])
			w.received += int64(n)
			if w.received-w.saved >= checkpointEvery {
				if err := w.checkpoint(ctx, s); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("%w: %v", ErrInterrupted, readErr)
		}
	}
}

// checkpoint makes what arrived durable and then tells the database, in
// that order: the database never knows of bytes the disk might lose.
func (w *partWriter) checkpoint(ctx context.Context, s *Service) error {
	if w.received == w.saved {
		return nil
	}
	if err := w.file.Sync(); err != nil {
		return fmt.Errorf("flush upload data: %w", err)
	}
	state, err := w.hasher.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return fmt.Errorf("save hash state: %w", err)
	}
	err = s.q.SaveUploadProgress(ctx, store.SaveUploadProgressParams{
		ID: w.id, Received: w.received, HashState: state, Now: s.now().Unix(),
	})
	if err != nil {
		return fmt.Errorf("save upload progress: %w", err)
	}
	w.saved = w.received
	return nil
}

// close saves the progress and closes the file, whatever happened before.
func (w *partWriter) close(ctx context.Context, s *Service) error {
	err := w.checkpoint(ctx, s)
	if closeErr := w.file.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("close upload file: %w", closeErr)
	}
	return err
}

// complete hands the finished file to the content store and marks the
// upload as staged.
func (s *Service) complete(ctx context.Context, row store.Upload, w *partWriter) error {
	path, err := s.partPath(row.ID)
	if err != nil {
		return err
	}
	contentType, err := sniff(path)
	if err != nil {
		return err
	}
	done := store.CompleteUploadParams{ID: row.ID, ContentType: contentType, Now: s.now().Unix()}
	if row.Kind == KindImage {
		// Checked while the file is still ours: what is not a picture
		// never reaches the store.
		info, err := s.probe(ctx, row.ID, path)
		if err != nil {
			return err
		}
		width, height := int64(info.Width), int64(info.Height)
		done.Width, done.Height = &width, &height
	}
	blob := storage.Blob{Hash: hex.EncodeToString(w.hasher.Sum(nil)), Size: w.received}
	if err := s.files.Adopt(ctx, path, blob); err != nil {
		return err
	}
	done.BlobHash = &blob.Hash
	err = s.q.CompleteUpload(ctx, done)
	if err != nil {
		return fmt.Errorf("finish upload: %w", err)
	}
	return nil
}

// sniff detects the content type from the first bytes of a file. What the
// client claims is never used.
func sniff(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open finished upload: %w", err)
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("read finished upload: %w", err)
	}
	return http.DetectContentType(head[:n]), nil
}

// Cancel removes an upload of the subject, finished or not. While another
// request is writing it, Cancel waits a moment for that request to end.
func (s *Service) Cancel(ctx context.Context, subject authz.Subject, id string) error {
	if _, err := Own(ctx, s.q, subject, id); err != nil {
		return err
	}
	if !s.lockWithin(ctx, id, cancelWait) {
		return ErrBusy
	}
	defer s.unlock(id)
	return s.remove(ctx, id)
}

// cancelWait is how long Cancel waits for a request that is still writing.
// A browser that cancels an upload drops the connection of that request
// and asks for the removal right away; the writer needs a moment to notice.
const cancelWait = 1500 * time.Millisecond

// lockWithin is lock with patience: it tries until the upload is free,
// the time is up or the request is gone.
func (s *Service) lockWithin(ctx context.Context, id string, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for !s.lock(id) {
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
	return true
}

// remove deletes the row and the partial file. The content of a finished
// upload stays in the store until nothing points to it (see storage).
func (s *Service) remove(ctx context.Context, id string) error {
	if _, err := s.q.DeleteUpload(ctx, id); err != nil {
		return fmt.Errorf("delete upload: %w", err)
	}
	path, err := s.partPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove upload file: %w", err)
	}
	return nil
}

// Cleanup removes uploads nothing happened to for longer than IdleTimeout,
// unfinished ones as well as finished ones nobody attached. It returns how
// many were removed.
func (s *Service) Cleanup(ctx context.Context) (int, error) {
	cutoff := s.now().Add(-IdleTimeout).Unix()
	removed := 0
	for {
		ids, err := s.q.ListIdleUploads(ctx, store.ListIdleUploadsParams{Cutoff: cutoff, MaxRows: cleanupBatch})
		if err != nil {
			return removed, fmt.Errorf("list idle uploads: %w", err)
		}
		progressed := false
		for _, id := range ids {
			if !s.lock(id) {
				continue // being written right now, so not idle after all
			}
			err := s.remove(ctx, id)
			s.unlock(id)
			if err != nil {
				return removed, err
			}
			removed++
			progressed = true
		}
		if len(ids) < cleanupBatch || !progressed {
			return removed, nil
		}
	}
}
