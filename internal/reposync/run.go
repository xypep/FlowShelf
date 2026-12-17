package reposync

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/entries"
	"github.com/xypep/flowshelf/internal/limits"
	"github.com/xypep/flowshelf/internal/repohost"
	"github.com/xypep/flowshelf/internal/store"
	"github.com/xypep/flowshelf/internal/uploads"
	"github.com/xypep/flowshelf/internal/validation"
)

const (
	// settle is how long a release rests before it is fetched. Authors
	// often publish first and attach the files minutes later; fetching at
	// once would take a release without its files.
	settle = 10 * time.Minute
	// firstRetry is the wait after the first failure that may pass by
	// itself; each further one doubles it, up to maxRetry or the interval
	// of the entry, whichever is shorter.
	firstRetry = 15 * time.Minute
	maxRetry   = 24 * time.Hour
)

// Result is what a check came to.
type Result struct {
	Status Status
	// Changed is true when the entry got a new version.
	Changed bool
	// SourceID is the host that was asked; Wait is set when it wants no
	// more requests until then.
	SourceID int64
	Wait     time.Time
}

// failure is why a check did not work.
type failure struct {
	// message tells the people who look after the entry.
	message string
	// temporary failures may pass by themselves: the check is tried again
	// sooner than the interval says, but not before wait.
	temporary bool
	wait      time.Time
	// internal is set for problems of this server (not of the host or the
	// rules); Run returns it so that it reaches the log.
	internal error
}

// outcome is the result of looking at the repository.
type outcome struct {
	fail *failure
	// note is something to tell about a check that worked.
	note string
	// changed is true when the entry got a new version.
	changed bool
	// etag, seen and seenFiles are what to remember for the next check.
	etag, seen, seenFiles string
	// again asks for the next check earlier than the interval says.
	again time.Time
	// wait is set when the host has almost no requests left until then.
	wait time.Time
}

// unchanged keeps what the row remembers.
func unchanged(r row) outcome {
	return outcome{etag: r.etag, seen: r.seen, seenFiles: r.seenFiles}
}

func failed(f failure) outcome { return outcome{fail: &f} }

// broken reports a problem of this server.
func broken(err error) outcome {
	return failed(failure{message: "Something went wrong on this server. The check is tried again.", temporary: true, internal: err})
}

// explain turns what a host answered into a message for people.
func explain(source Source, mode Mode, withToken bool, err error) failure {
	var limit *repohost.RateLimitError
	var status *repohost.StatusError
	f := failure{temporary: repohost.Temporary(err)}
	switch {
	case errors.As(err, &limit):
		f.wait = limit.Until
		f.message = fmt.Sprintf("%s answers no more requests for now. The check is tried again later.", source.Name)
	case errors.Is(err, repohost.ErrNotFound) && mode == Files:
		f.message = fmt.Sprintf("The repository, branch or path was not found on %s. It may be private, renamed or removed.", source.Name)
	case errors.Is(err, repohost.ErrNotFound):
		f.message = fmt.Sprintf("The repository was not found on %s. It may be private, renamed or removed.", source.Name)
	case errors.Is(err, repohost.ErrUnauthorized):
		f.message = fmt.Sprintf("%s did not accept the access token.", source.Name)
	case errors.Is(err, repohost.ErrForbidden):
		f.message = fmt.Sprintf("%s refused access to the repository.", source.Name)
	case errors.Is(err, repohost.ErrTooManyFiles):
		f.message = fmt.Sprintf("The folder holds more files than a version can take (%d).", entries.MaxFiles)
	case errors.Is(err, repohost.ErrRefused):
		f.message = fmt.Sprintf("%s pointed to an address this server does not fetch from.", source.Name)
	case errors.As(err, &status):
		f.message = fmt.Sprintf("%s answered with an error (%d).", source.Name, status.Status)
	default:
		f.message = fmt.Sprintf("%s could not be reached.", source.Name)
	}
	if errors.Is(err, repohost.ErrNotFound) && !withToken {
		f.message += " A private repository needs an access token."
	}
	return f
}

// claim marks the entry as being checked; false when it already is.
func (s *Service) claim(entryID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[entryID] {
		return false
	}
	s.running[entryID] = true
	return true
}

func (s *Service) release(entryID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, entryID)
}

// Run checks the repository of an entry once and, when it has something
// the entry does not, fetches it into a new version. What the check came
// to is stored with the sync and returned; the error is only set for
// problems of this server, and when ctx ends before the check does.
func (s *Service) Run(ctx context.Context, entryID int64) (Result, error) {
	if !s.claim(entryID) {
		return Result{}, ErrBusy
	}
	defer s.release(entryID)
	r, err := s.load(ctx, entryID)
	if err != nil {
		return Result{}, err
	}
	if on, err := s.Enabled(ctx); err != nil || !on {
		return Result{}, errors.Join(err, ErrDisabled)
	}
	out := s.check(ctx, r)
	// Storing the result must not be cut short by a shutdown.
	saveCtx := context.WithoutCancel(ctx)
	if ctx.Err() != nil {
		// Stopped half-way: nothing is known, the check is due as before.
		if err := s.setStatus(saveCtx, entryID, r.Status, r.Message); err != nil {
			return Result{}, err
		}
		return Result{}, ctx.Err()
	}
	result, err := s.record(saveCtx, r, out)
	if err != nil {
		return Result{}, err
	}
	if out.fail != nil && out.fail.internal != nil {
		return result, out.fail.internal
	}
	return result, nil
}

// check looks at the repository as the owner of the entry.
func (s *Service) check(ctx context.Context, r row) outcome {
	owner, problem, err := s.owner(ctx, r.EntryID)
	if err != nil {
		return broken(err)
	}
	if problem != "" {
		return failed(failure{message: problem})
	}
	token, err := s.openToken(r)
	if err != nil {
		return failed(failure{message: unreadableToken})
	}
	host, err := s.open(r.Source, token)
	if err != nil {
		return broken(fmt.Errorf("reach %s: %w", r.Source.Name, err))
	}
	job := job{Service: s, host: host, owner: owner, row: r}
	var out outcome
	if r.Mode == Releases {
		out = job.release(ctx)
	} else {
		out = job.files(ctx)
	}
	if budget := host.Budget(); budget.Known && budget.Remaining <= lowBudget && budget.Reset.After(s.now()) {
		out.wait = budget.Reset
	}
	return out
}

// owner returns the subject a check acts as: the owner of the entry, with
// the rights that account has now. problem is set when that account may
// not sync at the moment.
func (s *Service) owner(ctx context.Context, entryID int64) (authz.Subject, string, error) {
	var subject authz.Subject
	var status string
	var level store.RoleLevel
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.status, r.key, r.level
		FROM entries e JOIN users u ON u.id = e.owner_id JOIN roles r ON r.key = u.role
		WHERE e.id = ?`, entryID).Scan(&subject.UserID, &status, &subject.RoleKey, &level)
	if err != nil {
		return authz.Subject{}, "", fmt.Errorf("load entry owner: %w", err)
	}
	subject.Level = authz.LevelOf(level)
	switch {
	case status != string(store.UserActive):
		return subject, "The account of the entry's owner is not active, so nothing is fetched.", nil
	case !authz.CanOn(subject, authz.ConfigureSync, subject.UserID):
		return subject, "The owner of this entry may no longer sync from repositories.", nil
	}
	return subject, "", nil
}

// job is one check at work.
type job struct {
	*Service
	host  repohost.Host
	owner authz.Subject
	row   row
}

// plan is the new version a check wants to make.
type plan struct {
	label, changelog string
	// fetch are the files to get from the host, keep the files of the
	// current version that stay.
	fetch []repohost.File
	keep  []int64
	// etag, seen and seenFiles are remembered once the version exists.
	etag, seen, seenFiles string
}

// release follows the latest release.
func (j job) release(ctx context.Context) outcome {
	release, etag, err := j.host.LatestRelease(ctx, j.row.Repo, j.row.etag)
	switch {
	case errors.Is(err, repohost.ErrNotModified):
		return unchanged(j.row)
	case errors.Is(err, repohost.ErrNoRelease):
		// The hosts say "not found" for a repository without a release and
		// for one that is gone or closed alike; asking for the repository
		// itself tells the two apart.
		if _, err := j.host.Info(ctx, j.row.Repo); err != nil {
			return failed(explain(j.row.Source, Releases, j.row.HasToken, err))
		}
		return outcome{note: "The repository has not published a release yet."}
	case err != nil:
		return failed(explain(j.row.Source, Releases, j.row.HasToken, err))
	}
	mark := releaseMark(release)
	if mark == j.row.seen {
		return outcome{etag: etag, seen: mark}
	}
	if ready := release.PublishedAt.Add(settle); j.now().Before(ready) {
		out := unchanged(j.row)
		out.again, out.note = ready, fmt.Sprintf("%s was just published. It is fetched in a few minutes.", releaseName(release))
		return out
	}
	if len(release.Files) > entries.MaxFiles {
		return failed(failure{message: fmt.Sprintf("The release has %d files; a version can hold at most %d.", len(release.Files), entries.MaxFiles)})
	}
	changelog := release.Notes
	if strings.TrimSpace(changelog) == "" && release.Title != releaseName(release) {
		changelog = release.Title // better than nothing
	}
	entry, err := j.entries.Get(ctx, j.owner, j.row.EntryID)
	if err != nil {
		return j.entryProblem(err)
	}
	return j.add(ctx, entry, plan{label: releaseName(release), changelog: changelog, fetch: release.Files, etag: etag, seen: mark})
}

// releaseName is what a release is called: its tag, or its title.
func releaseName(release repohost.Release) string {
	if release.Tag != "" {
		return release.Tag
	}
	return release.Title
}

// releaseMark identifies a release together with its files: a release
// whose author attaches files later counts as new.
func releaseMark(release repohost.Release) string {
	lines := make([]string, len(release.Files))
	for i, file := range release.Files {
		lines[i] = fmt.Sprintf("%s\x00%d", file.Name, file.Size)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return release.ID + "#" + hex.EncodeToString(sum[:8])
}

// files follows a file or folder of a branch.
func (j job) files(ctx context.Context) outcome {
	snapshot, etag, err := j.host.Files(ctx, j.row.Repo, j.row.Ref, j.row.Path, j.row.etag)
	switch {
	case errors.Is(err, repohost.ErrNotModified):
		return unchanged(j.row)
	case err != nil:
		return failed(explain(j.row.Source, Files, j.row.HasToken, err))
	}
	switch count := len(snapshot.Files); {
	case count == 0:
		return failed(failure{message: "There are no files at this path."})
	case count > entries.MaxFiles:
		return failed(failure{message: fmt.Sprintf("The folder has %d files; a version can hold at most %d.", count, entries.MaxFiles)})
	}
	before := map[string]string{}
	if j.row.seenFiles != "" {
		// A list that cannot be read is simply fetched anew.
		_ = json.Unmarshal([]byte(j.row.seenFiles), &before)
	}
	after := make(map[string]string, len(snapshot.Files))
	for _, file := range snapshot.Files {
		after[file.Name] = file.SHA
	}
	encoded, err := json.Marshal(after)
	if err != nil {
		return broken(fmt.Errorf("encode file list: %w", err))
	}
	remember := outcome{etag: etag, seen: snapshot.Commit, seenFiles: string(encoded)}
	if sameFiles(before, after) {
		return remember // a commit that left these files alone
	}
	entry, err := j.entries.Get(ctx, j.owner, j.row.EntryID)
	if err != nil {
		return j.entryProblem(err)
	}
	p := plan{label: shortCommit(snapshot.Commit), changelog: snapshot.Message, etag: etag, seen: snapshot.Commit, seenFiles: string(encoded)}
	p.fetch, p.keep = splitFiles(snapshot.Files, before, entry.Files)
	return j.add(ctx, entry, p)
}

// sameFiles reports whether two file lists name the same content. A file
// without a hash is never known to be the same.
func sameFiles(before, after map[string]string) bool {
	if len(before) != len(after) {
		return false
	}
	for name, sha := range after {
		if old, ok := before[name]; !ok || sha == "" || old != sha {
			return false
		}
	}
	return true
}

// splitFiles sorts the files of a snapshot into those to fetch and those
// the current version already has unchanged (by the hash seen last time).
// When two files of the snapshot would get the same name here, all are
// fetched: keeping one of them would let the other take its place.
func splitFiles(files []repohost.File, before map[string]string, current []store.EntryFile) ([]repohost.File, []int64) {
	stored := make(map[string]int64, len(current))
	for _, file := range current {
		stored[strings.ToLower(file.Name)] = file.ID
	}
	names := map[string]int{}
	for _, file := range files {
		names[strings.ToLower(uploads.CleanFilename(file.Name))]++
	}
	unique := len(names) == len(files)
	var fetch []repohost.File
	var keep []int64
	for _, file := range files {
		id, have := stored[strings.ToLower(uploads.CleanFilename(file.Name))]
		if unique && have && file.SHA != "" && before[file.Name] == file.SHA {
			keep = append(keep, id)
			continue
		}
		fetch = append(fetch, file)
	}
	return fetch, keep
}

func shortCommit(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

// entryProblem explains why the owner cannot work on the entry.
func (j job) entryProblem(err error) outcome {
	switch {
	case errors.Is(err, entries.ErrNotFound):
		return failed(failure{message: "The owner of this entry can no longer open it."})
	case errors.Is(err, entries.ErrForbidden):
		return failed(failure{message: "The owner of this entry may no longer change it."})
	}
	return broken(err)
}

// add fetches the files of a plan and gives the entry the new version.
// Whatever goes wrong, no fetched file is left behind.
func (j job) add(ctx context.Context, entry entries.Entry, p plan) outcome {
	p.label = freeLabel(p.label, entry.Versions)
	note := "Fetching a new version."
	if p.label != "" {
		note = fmt.Sprintf("Fetching %s.", p.label)
	}
	if err := j.setStatus(ctx, j.row.EntryID, Found, note); err != nil {
		return broken(err)
	}
	var fetched []string
	discard := func() {
		for _, id := range fetched {
			// Best effort: what stays is removed with the other stale uploads.
			_ = j.uploads.Cancel(context.WithoutCancel(ctx), j.owner, id)
		}
	}
	for _, file := range p.fetch {
		id, err := j.fetch(ctx, entry.CategoryID, file)
		if err != nil {
			discard()
			return j.fileProblem(file.Name, err)
		}
		fetched = append(fetched, id)
	}
	err := j.entries.AddVersion(ctx, j.owner, j.row.EntryID, entries.VersionInput{
		Label: p.label, Changelog: clip(p.changelog, entries.ChangelogMaxLen), Uploads: fetched, Keep: p.keep,
	})
	if err != nil {
		discard()
		var problems validation.Errors
		if errors.As(err, &problems) {
			return failed(failure{message: joinProblems(problems)})
		}
		return j.entryProblem(err)
	}
	return outcome{changed: true, etag: p.etag, seen: p.seen, seenFiles: p.seenFiles}
}

// freeLabel fits a name from the repository to the rules for version
// names: short enough, and not taken by another version of the entry.
func freeLabel(label string, versions []entries.Version) string {
	label = strings.Join(strings.Fields(label), " ")
	if label == "" {
		return "" // numbered automatically
	}
	taken := func(candidate string) bool {
		for _, version := range versions {
			if strings.EqualFold(version.Label, candidate) {
				return true
			}
		}
		return false
	}
	base := clip(label, entries.VersionLabelMaxLen)
	for n := 2; taken(base); n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		base = clip(label, entries.VersionLabelMaxLen-len(suffix)) + suffix
	}
	return base
}

// clip cuts text to at most max characters; a cut shows as "…".
func clip(text string, max int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:max-1])) + "…"
}

func joinProblems(problems validation.Errors) string {
	messages := make([]string, 0, len(problems))
	for _, message := range problems {
		messages = append(messages, message)
	}
	sort.Strings(messages)
	return strings.Join(messages, " ")
}

var (
	// errShort means the host sent fewer bytes than it announced.
	errShort = errors.New("reposync: the file ended early")
)

// fetch downloads one file into a finished upload of the owner and
// returns its ID. The rules of the entry's category are checked before
// anything is downloaded whenever the host says the size in advance.
func (j job) fetch(ctx context.Context, categoryID int64, file repohost.File) (string, error) {
	size := file.Size
	var body io.ReadCloser
	if size < 0 {
		var err error
		if body, size, err = j.host.Open(ctx, file); err != nil {
			return "", err
		}
		defer func() { body.Close() }()
		if size < 0 {
			// Not even the answer says the size: collect the file first.
			spooled, n, err := j.spool(body)
			if err != nil {
				return "", err
			}
			defer os.Remove(spooled.Name())
			body.Close()
			body, size = spooled, n
		}
	}
	upload, err := j.uploads.CreateIn(ctx, j.owner, categoryID, file.Name, size)
	if err != nil {
		return "", err
	}
	if upload.Complete { // an empty file
		return upload.ID, nil
	}
	if body == nil {
		if body, _, err = j.host.Open(ctx, file); err != nil {
			_ = j.uploads.Cancel(context.WithoutCancel(ctx), j.owner, upload.ID)
			return "", err
		}
		defer func() { body.Close() }()
	}
	done, err := j.uploads.Append(ctx, j.owner, upload.ID, 0, body)
	if err == nil && !done.Complete {
		err = errShort
	}
	if err != nil {
		_ = j.uploads.Cancel(context.WithoutCancel(ctx), j.owner, upload.ID)
		return "", err
	}
	return upload.ID, nil
}

// spool writes a file of unknown size to a temporary file, up to the size
// limit of the instance, and returns it ready for reading.
func (j job) spool(body io.Reader) (*os.File, int64, error) {
	dir, err := j.Service.files.TempDir()
	if err != nil {
		return nil, 0, err
	}
	file, err := os.CreateTemp(dir, "sync-*")
	if err != nil {
		return nil, 0, fmt.Errorf("create temporary file: %w", err)
	}
	limit := j.uploads.MaxBytes()
	n, err := io.Copy(file, io.LimitReader(body, limit+1))
	if err == nil && n > limit {
		err = &uploads.RuleError{Rule: uploads.ErrTooLarge, Rules: limits.Rules{MaxBytes: limit}}
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		var rule *uploads.RuleError
		if errors.As(err, &rule) {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("%w: %v", uploads.ErrInterrupted, err)
	}
	return file, n, nil
}

// fileProblem explains why a file could not be fetched.
func (j job) fileProblem(name string, err error) outcome {
	var rule *uploads.RuleError
	switch {
	case errors.As(err, &rule):
		return failed(failure{message: fmt.Sprintf("%s: %s", name, rule.Message())})
	case errors.Is(err, uploads.ErrTooManyOpen):
		return failed(failure{message: "The owner of this entry has too many unfinished uploads."})
	case errors.Is(err, uploads.ErrForbidden):
		return failed(failure{message: "The owner of this entry may no longer upload files."})
	case errors.Is(err, uploads.ErrInterrupted), errors.Is(err, errShort), errors.Is(err, uploads.ErrTooMuchData):
		return failed(failure{message: fmt.Sprintf("%s: the download broke off.", name), temporary: true})
	case errors.Is(err, uploads.ErrNotFound), errors.Is(err, uploads.ErrBusy), errors.Is(err, uploads.ErrOffsetMismatch),
		errors.Is(err, uploads.ErrInvalidSize):
		return broken(fmt.Errorf("store %s: %w", name, err))
	}
	// Everything else comes from the host.
	f := explain(j.row.Source, j.row.Mode, j.row.HasToken, err)
	f.message = fmt.Sprintf("%s: %s", name, f.message)
	return failed(f)
}

func (s *Service) setStatus(ctx context.Context, entryID int64, status Status, message string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE entry_sync SET status = ?, message = ? WHERE entry_id = ?`, status, message, entryID)
	if err != nil {
		return fmt.Errorf("save sync status: %w", err)
	}
	return nil
}

// retryIn is how long to wait after the n-th failure in a row that may
// pass by itself.
func retryIn(failures int, interval time.Duration) time.Duration {
	limit := maxRetry
	if interval < limit {
		limit = interval
	}
	wait := firstRetry
	for i := 1; i < failures && wait < limit; i++ {
		wait *= 2
	}
	if wait > limit {
		wait = limit
	}
	return wait
}

// sameSync matches the sync of an entry only while it still follows what
// the check looked at: a result for a source the member has replaced in
// the meantime is dropped.
const sameSync = `entry_id = ? AND host_id = ? AND repo = ? AND mode = ? AND path = ? AND ref = ?`

// record stores what a check came to and when the next one is due.
func (s *Service) record(ctx context.Context, r row, out outcome) (Result, error) {
	now := s.now()
	result := Result{SourceID: r.Source.ID, Wait: out.wait}
	if out.fail != nil {
		failures := r.Failures + 1
		next := now.Add(r.Interval)
		if out.fail.temporary {
			next = now.Add(retryIn(failures, r.Interval))
			if out.fail.wait.After(next) {
				next = out.fail.wait
			}
		}
		result.Status = Failed
		if out.fail.wait.After(result.Wait) {
			result.Wait = out.fail.wait
		}
		_, err := s.db.ExecContext(ctx, `
			UPDATE entry_sync SET status = 'failed', message = ?, failures = ?, checked_at = ?, next_at = ?, updated_at = ?
			WHERE `+sameSync, out.fail.message, failures, now.Unix(), next.Unix(), now.Unix(),
			r.EntryID, r.Source.ID, r.Repo, r.Mode, r.Path, r.Ref)
		if err != nil {
			return Result{}, fmt.Errorf("save sync result: %w", err)
		}
		return result, nil
	}
	next := now.Add(r.Interval)
	if !out.again.IsZero() {
		next = out.again
	}
	changed := sql.NullInt64{}
	if out.changed {
		changed = sql.NullInt64{Int64: now.Unix(), Valid: true}
	}
	result.Status, result.Changed = OK, out.changed
	_, err := s.db.ExecContext(ctx, `
		UPDATE entry_sync
		SET status = 'ok', message = ?, etag = ?, seen = ?, seen_files = ?, failures = 0,
		    checked_at = ?, changed_at = COALESCE(?, changed_at), next_at = ?, updated_at = ?
		WHERE `+sameSync,
		out.note, out.etag, out.seen, out.seenFiles, now.Unix(), changed, next.Unix(), now.Unix(),
		r.EntryID, r.Source.ID, r.Repo, r.Mode, r.Path, r.Ref)
	if err != nil {
		return Result{}, fmt.Errorf("save sync result: %w", err)
	}
	return result, nil
}
