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
	"github.com/xypep/flowshelf/internal/secretbox"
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
	// ErrDisabled means repository sync is switched off for the instance.
	ErrDisabled = errors.New("reposync: sync is switched off")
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
	TokenField    = "token"
)

// TokenMaxLen is the longest access token that is accepted. The tokens of
// the known hosts are far shorter.
const TokenMaxLen = 500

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
	// Token is a new access token for a private repository. Empty keeps
	// the stored one, unless ClearToken asks to forget it.
	Token      string
	ClearToken bool
}

// Checked is a Config that passed validation and whose repository the
// host knows.
type Checked struct {
	Source Source
	// Config holds the cleaned values.
	Config Config
	// Info is what the host says about the repository.
	Info repohost.Info
	// token is a new token to store; clear forgets the stored one.
	token string
	clear bool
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
	// HasToken says an access token is stored. The token itself is never
	// handed out.
	HasToken bool
	Status   Status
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
	// box seals access tokens; nil when the instance has no secret key.
	box *secretbox.Box
	// enabled is the switch from the config file; the setting in the
	// database overrides it (see Enabled).
	enabled bool

	// running holds the entries a check is working on, paused the sources
	// the scheduler leaves alone and until when.
	mu      sync.Mutex
	running map[int64]bool
	paused  map[int64]time.Time
	// ask is how long a form waits for the host to answer.
	ask time.Duration
}

// askTimeout bounds the question a form asks a host: a member waits for
// the answer, and a host that never gives one must not hold the request.
const askTimeout = 20 * time.Second

// Options set up a Service.
type Options struct {
	// UserAgent names this program to the hosts.
	UserAgent string
	// Secret is the secret key of the instance. Access tokens are stored
	// encrypted with a key derived from it; without it none can be stored.
	Secret []byte
	// Enabled is the switch from the config file. It holds until an admin
	// flips the switch in the settings.
	Enabled bool
}

// NewService returns a Service that fetches over the network.
func NewService(conn *sql.DB, entryService *entries.Service, uploadService *uploads.Service, files *storage.Store, o Options) *Service {
	s := &Service{
		db: conn, entries: entryService, uploads: uploadService, files: files, now: time.Now, running: map[int64]bool{},
		paused: map[int64]time.Time{}, enabled: o.Enabled, ask: askTimeout,
		open: func(source Source, token string) (repohost.Host, error) {
			return repohost.New(repohost.Options{Kind: source.Kind, BaseURL: source.BaseURL, Token: token, UserAgent: o.UserAgent})
		},
	}
	if len(o.Secret) > 0 {
		// The only way this fails is an empty secret.
		s.box, _ = secretbox.New(o.Secret, "sync-token")
	}
	return s
}

// tokenContext ties a sealed token to its entry: copied to another row it
// does not open.
func tokenContext(entryID int64) string { return fmt.Sprintf("entry:%d", entryID) }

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
	out.token, out.clear = strings.TrimSpace(in.Token), in.ClearToken && strings.TrimSpace(in.Token) == ""
	switch {
	case out.token == "":
	case len(out.token) > TokenMaxLen || strings.ContainsFunc(out.token, func(r rune) bool { return r <= ' ' || r == 0x7f }):
		errs.Add(TokenField, "That does not look like an access token. Paste it without spaces or line breaks.")
	case s.box == nil:
		errs.Add(TokenField, "Access tokens cannot be stored: this server has no secret key.")
	}
	return out, errs.OrNil()
}

// Check validates a Config and asks the host about the repository, so
// that a typo shows now and not hours later in a failed check. Problems
// come back as validation.Errors.
func (s *Service) Check(ctx context.Context, subject authz.Subject, in Config) (Checked, error) {
	return s.checkWith(ctx, subject, in, nil)
}

// checkWith is Check for an entry that may already have a sync: its stored
// token is used when the input brings no new one and stays on the host.
func (s *Service) checkWith(ctx context.Context, subject authz.Subject, in Config, current *row) (Checked, error) {
	if !authz.CanOn(subject, authz.ConfigureSync, subject.UserID) {
		return Checked{}, ErrForbidden
	}
	checked, err := s.clean(ctx, in)
	if err != nil {
		return Checked{}, err
	}
	token := checked.token
	if token == "" && !checked.clear && current != nil && current.token != nil && current.Source.ID == checked.Source.ID {
		if token, err = s.openToken(*current); err != nil {
			return Checked{}, validation.Errors{TokenField: unreadableToken + " Or remove it."}
		}
	}
	host, err := s.open(checked.Source, token)
	if err != nil {
		return Checked{}, fmt.Errorf("reach %s: %w", checked.Source.Name, err)
	}
	asking, cancel := context.WithTimeout(ctx, s.ask)
	defer cancel()
	if checked.Info, err = host.Info(asking, checked.Config.Repo); err != nil {
		// The caller gave up: nothing to explain. Our own patience running
		// out is a host that cannot be reached.
		if ctx.Err() != nil {
			return Checked{}, ctx.Err()
		}
		problem := explain(checked.Source, checked.Config.Mode, token != "", err)
		field := RepoField
		if errors.Is(err, repohost.ErrUnauthorized) {
			field = TokenField
		}
		return Checked{}, validation.Errors{field: problem.message}
	}
	return checked, nil
}

// unreadableToken tells that a stored token was sealed with another
// secret key (or is damaged).
const unreadableToken = "The stored access token can no longer be read. Enter it again."

// openToken returns the access token of a sync, "" when it has none.
func (s *Service) openToken(r row) (string, error) {
	if r.token == nil {
		return "", nil
	}
	if s.box == nil {
		return "", secretbox.ErrUnreadable
	}
	plain, err := s.box.Open(r.token, tokenContext(r.EntryID))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Configure checks a Config and makes it the sync of the entry. The first
// check is due at once.
func (s *Service) Configure(ctx context.Context, subject authz.Subject, entryID int64, in Config) (Checked, error) {
	if err := s.allowed(ctx, subject, entryID); err != nil {
		return Checked{}, err
	}
	var current *row
	switch r, err := s.load(ctx, entryID); {
	case err == nil:
		current = &r
	case !errors.Is(err, ErrNotConfigured):
		return Checked{}, err
	}
	checked, err := s.checkWith(ctx, subject, in, current)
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
// alone keeps it. The stored token stays unless the Config brings a new
// one, asks to forget it, or names another host: a token is never sent
// to a host it was not entered for.
func (s *Service) Save(ctx context.Context, subject authz.Subject, entryID int64, checked Checked) error {
	if err := s.allowed(ctx, subject, entryID); err != nil {
		return err
	}
	c := checked.Config
	now := s.now().Unix()
	interval := int64(c.Interval / time.Second)
	current, err := s.load(ctx, entryID)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotConfigured) {
		return err
	}
	var token []byte
	switch {
	case checked.token != "":
		if s.box == nil {
			return validation.Errors{TokenField: "Access tokens cannot be stored: this server has no secret key."}
		}
		if token, err = s.box.Seal([]byte(checked.token), tokenContext(entryID)); err != nil {
			return fmt.Errorf("seal access token: %w", err)
		}
	case !checked.clear && exists && current.Source.ID == c.SourceID:
		token = current.token
	}
	sameToken := exists && checked.token == "" && (token == nil) == (current.token == nil)
	switch {
	case !exists:
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO entry_sync (entry_id, host_id, repo, mode, path, ref, interval_s, token, next_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			entryID, c.SourceID, c.Repo, c.Mode, c.Path, c.Ref, interval, token, now, now, now)
	case current.follows(c) && sameToken:
		next := now
		if !current.CheckedAt.IsZero() && current.Status == OK {
			next = current.CheckedAt.Add(c.Interval).Unix()
		}
		_, err = s.db.ExecContext(ctx, `UPDATE entry_sync SET interval_s = ?, next_at = ?, updated_at = ? WHERE entry_id = ?`,
			interval, next, now, entryID)
	case current.follows(c):
		// Another token can see other things: ask anew, and at once.
		_, err = s.db.ExecContext(ctx, `
			UPDATE entry_sync SET interval_s = ?, token = ?, etag = '', failures = 0, next_at = ?, updated_at = ? WHERE entry_id = ?`,
			interval, token, now, now, entryID)
	default:
		_, err = s.db.ExecContext(ctx, `
			UPDATE entry_sync
			SET host_id = ?, repo = ?, mode = ?, path = ?, ref = ?, interval_s = ?, token = ?,
			    status = 'pending', message = '', etag = '', seen = '', seen_files = '', failures = 0,
			    checked_at = NULL, next_at = ?, updated_at = ?
			WHERE entry_id = ?`,
			c.SourceID, c.Repo, c.Mode, c.Path, c.Ref, interval, token, now, now, entryID)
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

// CheckNow makes the check of the entry due at once, whatever its
// interval and however long a failed check would still wait. The caller
// wakes the scheduler.
func (s *Service) CheckNow(ctx context.Context, subject authz.Subject, entryID int64) error {
	if err := s.allowed(ctx, subject, entryID); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE entry_sync SET next_at = ? WHERE entry_id = ?`, s.now().Unix(), entryID)
	if err != nil {
		return fmt.Errorf("make check due: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotConfigured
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
	// token is the sealed access token, nil when there is none.
	token []byte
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
		       s.status, s.message, s.failures, s.checked_at, s.changed_at, s.next_at, s.etag, s.seen, s.seen_files, s.token
		FROM entry_sync s JOIN sync_hosts h ON h.id = s.host_id
		WHERE s.entry_id = ?`, entryID).
		Scan(&r.EntryID, &r.Source.ID, &r.Source.Kind, &r.Source.Name, &r.Source.BaseURL, &r.Repo, &r.Mode, &r.Path, &r.Ref, &interval,
			&r.Status, &r.Message, &r.Failures, &checked, &changed, &next, &r.etag, &r.seen, &r.seenFiles, &r.token)
	if errors.Is(err, sql.ErrNoRows) {
		return row{}, ErrNotConfigured
	}
	if err != nil {
		return row{}, fmt.Errorf("load sync: %w", err)
	}
	r.HasToken = r.token != nil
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

// StatusOf returns the sync status of those of the entries that are
// synced. The caller may see the entries.
func (s *Service) StatusOf(ctx context.Context, entryIDs []int64) (map[int64]Status, error) {
	out := map[int64]Status{}
	if len(entryIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(entryIDs))
	for i, id := range entryIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT entry_id, status FROM entry_sync WHERE entry_id IN (?`+strings.Repeat(", ?", len(args)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("list sync status: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var status Status
		if err := rows.Scan(&id, &status); err != nil {
			return nil, fmt.Errorf("read sync status: %w", err)
		}
		out[id] = status
	}
	return out, rows.Err()
}
