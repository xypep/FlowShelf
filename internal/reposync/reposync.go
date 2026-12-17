// Package reposync keeps entries up to date from a repository: the files
// of its latest release, or a file or folder of a branch. A check asks the
// host what is there, and only when that differs from what the entry has
// does it fetch files and give the entry a new version.
package reposync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/storage"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
)

var (
	// ErrNotFound covers entries that do not exist and entries the subject
	// may not see.
	ErrNotFound = errors.New("reposync: entry not found")
	// ErrForbidden means the subject may not set up syncing for the entry.
	ErrForbidden = errors.New("reposync: not allowed to sync this entry")
	// ErrNotConfigured means the entry is not synced from a repository.
	ErrNotConfigured = errors.New("reposync: the entry is not synced")
	// ErrBusy means the entry is being checked right now.
	ErrBusy = errors.New("reposync: the entry is being checked right now")
)

// Mode says what of a repository an entry follows.
type Mode string

const (
	// Releases follows the files of the latest release.
	Releases Mode = "releases"
	// Files follows a file, or the files directly in a folder, of a branch.
	Files Mode = "files"
)

// Status is what the last check of an entry came to.
type Status string

const (
	// Pending: not checked yet.
	Pending Status = "pending"
	// OK: the entry has what the repository has.
	OK Status = "ok"
	// Found: something new was seen and is being fetched.
	Found Status = "found"
	// Failed: the last check did not work; the message says why.
	Failed Status = "failed"
)

// Intervals are the times between two checks an entry can choose from.
var Intervals = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// DefaultInterval is the interval a new sync starts with.
const DefaultInterval = 24 * time.Hour

// Form controls problems are reported on.
const (
	SourceField   = "source"
	RepoField     = "repo"
	ModeField     = "mode"
	PathField     = "path"
	RefField      = "ref"
	IntervalField = "interval"
)

// Source is a service repositories are fetched from (a row of sync_hosts).
type Source struct {
	ID      int64
	Kind    repohost.Kind
	Name    string
	BaseURL string
}

// Config is what a member chooses for the sync of an entry.
type Config struct {
	SourceID int64
	// Repo is the repository as typed: "owner/name" or its address.
	Repo string
	Mode Mode
	// Path and Ref only matter for Files: the file or folder ("" is the
	// root) and the branch or tag ("" is the default branch).
	Path, Ref string
	Interval  time.Duration
}

// Checked is a Config that passed validation and whose repository the
// host knows.
type Checked struct {
	Source Source
	// Config holds the cleaned values.
	Config Config
	// Info is what the host says about the repository.
	Info repohost.Info
}

// State is the sync of one entry: what it follows and how the last check
// went.
type State struct {
	EntryID   int64
	Source    Source
	Repo      string
	Mode      Mode
	Path, Ref string
	Interval  time.Duration
	Status    Status
	// Message explains a failure, or notes something about a check that
	// worked ("no release yet").
	Message string
	// Failures counts failed checks in a row.
	Failures int
	// CheckedAt and ChangedAt are zero until the first check, and the
	// first check that brought a version.
	CheckedAt, ChangedAt time.Time
	NextAt               time.Time
}

// Opener returns the Host for a source, with a token or without ("").
type Opener func(source Source, token string) (repohost.Host, error)

// Service configures and runs the sync of entries.
type Service struct {
	db      *sql.DB
	entries *entries.Service
	uploads *uploads.Service
	files   *storage.Store
	open    Opener
	now     func() time.Time

	// running holds the entries a check is working on.
	mu      sync.Mutex
	running map[int64]bool
}

// NewService returns a Service that fetches over the network and names
// itself to hosts with userAgent.
func NewService(conn *sql.DB, entryService *entries.Service, uploadService *uploads.Service, files *storage.Store, userAgent string) *Service {
	return &Service{
		db: conn, entries: entryService, uploads: uploadService, files: files, now: time.Now, running: map[int64]bool{},
		open: func(source Source, token string) (repohost.Host, error) {
			return repohost.New(repohost.Options{Kind: source.Kind, BaseURL: source.BaseURL, Token: token, UserAgent: userAgent})
		},
	}
}

// UseHosts replaces how hosts are reached. Tests use it to answer for the
// hosts themselves.
func (s *Service) UseHosts(open Opener) { s.open = open }

// Sources lists the services members can choose from, GitHub first, then
// by name.
func (s *Service) Sources(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, name, base_url FROM sync_hosts ORDER BY id <> 1, name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("list sync sources: %w", err)
	}
	defer rows.Close()
	var sources []Source
	for rows.Next() {
		var source Source
		if err := rows.Scan(&source.ID, &source.Kind, &source.Name, &source.BaseURL); err != nil {
			return nil, fmt.Errorf("read sync source: %w", err)
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

func (s *Service) source(ctx context.Context, id int64) (Source, bool, error) {
	source := Source{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT kind, name, base_url FROM sync_hosts WHERE id = ?`, id).
		Scan(&source.Kind, &source.Name, &source.BaseURL)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, false, nil
	}
	if err != nil {
		return Source{}, false, fmt.Errorf("load sync source: %w", err)
	}
	return source, true, nil
}

// ValidInterval reports whether d is one of the intervals on offer.
func ValidInterval(d time.Duration) bool {
	for _, interval := range Intervals {
		if interval == d {
			return true
		}
	}
	return false
}

// clean checks everything about a Config that needs no network.
func (s *Service) clean(ctx context.Context, in Config) (Checked, error) {
	errs := validation.Errors{}
	out := Checked{Config: Config{SourceID: in.SourceID, Mode: in.Mode, Interval: in.Interval}}
	source, ok, err := s.source(ctx, in.SourceID)
	if err != nil {
		return Checked{}, err
	}
	if !ok {
		errs.Add(SourceField, "Choose where the repository is hosted.")
	}
	out.Source = source
	switch {
	case strings.TrimSpace(in.Repo) == "":
		errs.Add(RepoField, "Name the repository, for example owner/name.")
	case ok:
		if out.Config.Repo, err = repohost.CleanRepo(source.Kind, source.BaseURL, in.Repo); err != nil {
			errs.Add(RepoField, fmt.Sprintf("Name the repository as owner/name, or paste its address on %s.", source.Name))
		}
	}
	switch in.Mode {
	case Releases: // path and branch do not apply
	case Files:
		if out.Config.Path, err = repohost.CleanPath(in.Path); err != nil {
			errs.Add(PathField, "Name a file or folder inside the repository, for example dist/plugin.zip.")
		}
		if out.Config.Ref, err = repohost.CleanRef(in.Ref); err != nil {
			errs.Add(RefField, "That is not the name of a branch or tag.")
		}
	default:
		errs.Add(ModeField, "Choose what to follow: releases or files.")
	}
	if !ValidInterval(in.Interval) {
		errs.Add(IntervalField, "Choose how often to check.")
	}
	return out, errs.OrNil()
}

// Check validates a Config and asks the host about the repository, so
// that a typo shows now and not hours later in a failed check. Problems
// come back as validation.Errors.
func (s *Service) Check(ctx context.Context, subject authz.Subject, in Config) (Checked, error) {
	if !authz.CanOn(subject, authz.ConfigureSync, subject.UserID) {
		return Checked{}, ErrForbidden
	}
	checked, err := s.clean(ctx, in)
	if err != nil {
		return Checked{}, err
	}
	host, err := s.open(checked.Source, "")
	if err != nil {
		return Checked{}, fmt.Errorf("reach %s: %w", checked.Source.Name, err)
	}
	if checked.Info, err = host.Info(ctx, checked.Config.Repo); err != nil {
		if ctx.Err() != nil {
			return Checked{}, ctx.Err()
		}
		problem := explain(checked.Source, checked.Config.Mode, err)
		return Checked{}, validation.Errors{RepoField: problem.message}
	}
	return checked, nil
}

// Configure checks a Config and makes it the sync of the entry. The first
// check is due at once.
func (s *Service) Configure(ctx context.Context, subject authz.Subject, entryID int64, in Config) (Checked, error) {
	if err := s.allowed(ctx, subject, entryID); err != nil {
		return Checked{}, err
	}
	checked, err := s.Check(ctx, subject, in)
	if err != nil {
		return Checked{}, err
	}
	return checked, s.Save(ctx, subject, entryID, checked)
}

// allowed reports whether the subject may set up the sync of the entry.
func (s *Service) allowed(ctx context.Context, subject authz.Subject, entryID int64) error {
	entry, err := s.entries.Get(ctx, subject, entryID)
	if errors.Is(err, entries.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !authz.CanOn(subject, authz.ConfigureSync, entry.OwnerID) {
		return ErrForbidden
	}
	return nil
}

// Save stores a checked Config as the sync of the entry. A change of what
// is followed forgets what earlier checks saw; a change of the interval
// alone keeps it.
func (s *Service) Save(ctx context.Context, subject authz.Subject, entryID int64, checked Checked) error {
	if err := s.allowed(ctx, subject, entryID); err != nil {
		return err
	}
	c := checked.Config
	now := s.now().Unix()
	current, err := s.load(ctx, entryID)
	switch {
	case errors.Is(err, ErrNotConfigured):
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO entry_sync (entry_id, host_id, repo, mode, path, ref, interval_s, next_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			entryID, c.SourceID, c.Repo, c.Mode, c.Path, c.Ref, int64(c.Interval/time.Second), now, now, now)
	case err != nil:
		return err
	case current.follows(c):
		next := now
		if !current.CheckedAt.IsZero() && current.Status == OK {
			next = current.CheckedAt.Add(c.Interval).Unix()
		}
		_, err = s.db.ExecContext(ctx, `UPDATE entry_sync SET interval_s = ?, next_at = ?, updated_at = ? WHERE entry_id = ?`,
			int64(c.Interval/time.Second), next, now, entryID)
	default:
		_, err = s.db.ExecContext(ctx, `
			UPDATE entry_sync
			SET host_id = ?, repo = ?, mode = ?, path = ?, ref = ?, interval_s = ?,
			    status = 'pending', message = '', etag = '', seen = '', seen_files = '', failures = 0,
			    checked_at = NULL, next_at = ?, updated_at = ?
			WHERE entry_id = ?`,
			c.SourceID, c.Repo, c.Mode, c.Path, c.Ref, int64(c.Interval/time.Second), now, now, entryID)
	}
	if err != nil {
		return fmt.Errorf("save sync: %w", err)
	}
	return nil
}

// Remove stops syncing the entry. Its versions stay as they are.
func (s *Service) Remove(ctx context.Context, subject authz.Subject, entryID int64) error {
	if err := s.allowed(ctx, subject, entryID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM entry_sync WHERE entry_id = ?`, entryID); err != nil {
		return fmt.Errorf("remove sync: %w", err)
	}
	return nil
}

// Of returns the sync of an entry the caller may see; ok is false when
// the entry is not synced.
func (s *Service) Of(ctx context.Context, entryID int64) (State, bool, error) {
	row, err := s.load(ctx, entryID)
	if errors.Is(err, ErrNotConfigured) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	return row.State, true, nil
}

// row is a State with what only checks need.
type row struct {
	State
	etag, seen, seenFiles string
}

// follows reports whether the row already follows what c names.
func (r row) follows(c Config) bool {
	return r.Source.ID == c.SourceID && r.Repo == c.Repo && r.Mode == c.Mode && r.Path == c.Path && r.Ref == c.Ref
}

func (s *Service) load(ctx context.Context, entryID int64) (row, error) {
	var r row
	var interval, next int64
	var checked, changed sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.entry_id, h.id, h.kind, h.name, h.base_url, s.repo, s.mode, s.path, s.ref, s.interval_s,
		       s.status, s.message, s.failures, s.checked_at, s.changed_at, s.next_at, s.etag, s.seen, s.seen_files
		FROM entry_sync s JOIN sync_hosts h ON h.id = s.host_id
		WHERE s.entry_id = ?`, entryID).
		Scan(&r.EntryID, &r.Source.ID, &r.Source.Kind, &r.Source.Name, &r.Source.BaseURL, &r.Repo, &r.Mode, &r.Path, &r.Ref, &interval,
			&r.Status, &r.Message, &r.Failures, &checked, &changed, &next, &r.etag, &r.seen, &r.seenFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return row{}, ErrNotConfigured
	}
	if err != nil {
		return row{}, fmt.Errorf("load sync: %w", err)
	}
	r.Interval = time.Duration(interval) * time.Second
	r.NextAt = time.Unix(next, 0)
	if checked.Valid {
		r.CheckedAt = time.Unix(checked.Int64, 0)
	}
	if changed.Valid {
		r.ChangedAt = time.Unix(changed.Int64, 0)
	}
	return r, nil
}
