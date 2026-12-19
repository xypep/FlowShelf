// Package repohost talks to the services that host repositories: GitHub,
// Forgejo/Gitea and GitLab. All of them answer the same few questions
// through one interface, so the sync does not care which one it asks.
package repohost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/xypep/flowshelf/internal/netguard"
)

// Kind names the software a host runs.
type Kind string

// The kinds of hosts there are.
const (
	GitHub Kind = "github"
	Gitea  Kind = "gitea" // Forgejo speaks the same API
	GitLab Kind = "gitlab"
)

// Kinds lists the kinds in the order they are offered.
var Kinds = []Kind{GitHub, Gitea, GitLab}

// Label names a kind for people.
func (k Kind) Label() string {
	switch k {
	case GitHub:
		return "GitHub"
	case Gitea:
		return "Forgejo / Gitea"
	case GitLab:
		return "GitLab"
	}
	return string(k)
}

// Valid reports whether k is a kind this package can talk to.
func (k Kind) Valid() bool { return k == GitHub || k == Gitea || k == GitLab }

// What a host can answer with instead of data.
var (
	// ErrNotModified: nothing changed since the answer the ETag came from.
	ErrNotModified = errors.New("not modified")
	// ErrNotFound: the repository, branch or path does not exist, or the
	// token (or the lack of one) does not let us see it.
	ErrNotFound = errors.New("not found on the host")
	// ErrNoRelease: the repository exists but has published no release.
	ErrNoRelease = errors.New("the repository has no release")
	// ErrUnauthorized: the host does not accept the token.
	ErrUnauthorized = errors.New("the host rejected the token")
	// ErrForbidden: the token is known but may not read this.
	ErrForbidden = errors.New("the host refused access")
	// ErrTooManyFiles: a folder holds more files than one answer lists.
	ErrTooManyFiles = errors.New("too many files in the folder")
	// ErrRefused: an address the host pointed to is not one this server
	// fetches from (see the guard in client.go).
	ErrRefused = netguard.ErrRefused
)

// RateLimitError says the host wants no more requests until Until.
type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string {
	return "rate limit of the host reached until " + e.Until.UTC().Format(time.RFC3339)
}

// StatusError is an answer of the host that fits none of the above.
type StatusError struct {
	Status int
}

func (e *StatusError) Error() string { return fmt.Sprintf("the host answered %d", e.Status) }

// Temporary reports whether asking again later can help: the network
// failed, the host had a problem or asked us to slow down. A missing
// repository or a rejected token stays that way until somebody acts.
func Temporary(err error) bool {
	var limit *RateLimitError
	var status *StatusError
	switch {
	case err == nil:
		return false
	case errors.As(err, &limit):
		return true
	case errors.As(err, &status):
		return status.Status >= 500 || status.Status == http.StatusRequestTimeout
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrNoRelease), errors.Is(err, ErrUnauthorized),
		errors.Is(err, ErrForbidden), errors.Is(err, ErrTooManyFiles), errors.Is(err, ErrRefused):
		return false
	}
	return true // network errors, timeouts, broken answers
}

// Info describes a repository.
type Info struct {
	// Name is the short name ("factorio-bus"), Owner who it belongs to
	// ("lumen", for GitLab the whole group path).
	Name, Owner string
	Description string
	// License is the SPDX identifier when the host knows it ("MIT").
	License string
	// URL is the page of the repository for people.
	URL           string
	DefaultBranch string
}

// File is something the host can send: an attachment of a release, a
// source archive or a file of the repository.
type File struct {
	Name string
	// Size in bytes; -1 when the host does not say before sending.
	Size int64
	// SHA identifies the content of a repository file (the Git blob);
	// empty for release files.
	SHA string
	// location is where Open fetches it from, accept the media type to
	// ask for.
	location, accept string
}

// Release is the latest published release of a repository.
type Release struct {
	// ID tells releases apart: it changes when a new one is published.
	ID string
	// Tag is the name of the version ("v1.4.2"), Title what the author
	// called the release, Notes the text that came with it.
	Tag, Title, Notes string
	URL               string
	PublishedAt       time.Time
	// Files are the attachments; a release without any carries its source
	// archive instead.
	Files []File
}

// Snapshot is a file, or the files directly in a folder, as of a commit.
type Snapshot struct {
	// Commit is the last commit that touched the path; Message what it said.
	Commit, Message string
	Files           []File
}

// Budget is what the host said about its rate limit in its last answer.
type Budget struct {
	// Known is false for hosts that do not tell.
	Known     bool
	Remaining int
	Reset     time.Time
}

// Host answers questions about the repositories of one service, with or
// without a token. A repository is named by its path ("owner/name"),
// cleaned by CleanRepo.
type Host interface {
	// Info describes the repository.
	Info(ctx context.Context, repo string) (Info, error)
	// LatestRelease returns the latest release. With the ETag of an
	// earlier answer it returns ErrNotModified when nothing changed.
	LatestRelease(ctx context.Context, repo, etag string) (Release, string, error)
	// Files lists the file at path, or the files directly in that folder,
	// on a branch ("" is the default branch, "" the root folder). With the
	// ETag of an earlier answer it returns ErrNotModified when no commit
	// touched the path since.
	Files(ctx context.Context, repo, ref, path, etag string) (Snapshot, string, error)
	// Open starts sending a file. The size is -1 when even the answer does
	// not say it. The caller closes the reader.
	Open(ctx context.Context, file File) (io.ReadCloser, int64, error)
	// Budget reports the rate limit as of the last answer.
	Budget() Budget
}

// Options say which host to talk to and how.
type Options struct {
	Kind Kind
	// BaseURL is the address of the service for people, e.g.
	// "https://github.com" or "https://codeberg.org".
	BaseURL string
	// Token gives access to private repositories; empty for none.
	Token string
	// UserAgent names this program to the host.
	UserAgent string
	// Client replaces the guarded HTTP client; only tests need that.
	Client *http.Client
}

// New returns the Host for the options.
func New(o Options) (Host, error) {
	base, err := CleanBaseURL(o.BaseURL)
	if err != nil {
		return nil, err
	}
	c := newClient(base, o)
	var host interface {
		Host
		setToken(string)
	}
	switch o.Kind {
	case GitHub:
		host = newGitHub(c, base)
	case Gitea:
		host = newGitea(c, base)
	case GitLab:
		host = newGitLab(c, base)
	default:
		return nil, fmt.Errorf("unknown kind of repository host %q", o.Kind)
	}
	host.setToken(strings.TrimSpace(o.Token))
	return host, nil
}

// CleanBaseURL checks the address of a host and returns it without a
// trailing slash: http or https, a host name, an optional path, nothing
// else (no credentials, query or fragment).
func CleanBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address of a repository host must look like https://example.org")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

var repoSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// CleanRepo turns what a member typed into the path of a repository:
// "owner/name", for GitLab also "group/subgroup/name". A pasted address of
// the repository on the same host works too.
func CleanRepo(kind Kind, baseURL, typed string) (string, error) {
	path := strings.TrimSpace(typed)
	if strings.Contains(path, "://") {
		u, err := url.Parse(path)
		base, baseErr := url.Parse(baseURL)
		if err != nil || baseErr != nil || !strings.EqualFold(u.Host, base.Host) {
			return "", errors.New("the address belongs to another host than the one selected")
		}
		path = strings.TrimPrefix(u.Path, strings.TrimRight(base.Path, "/"))
		if at := strings.Index(path, "/-/"); at >= 0 { // GitLab: /group/name/-/releases
			path = path[:at]
		}
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	segments := strings.Split(path, "/")
	most := 2
	if kind == GitLab {
		most = 10
	} else if len(segments) > 2 && strings.Contains(typed, "://") {
		segments = segments[:2] // /owner/name/releases/tag/v1
	}
	if len(segments) < 2 || len(segments) > most {
		return "", errors.New("name the repository as owner/name")
	}
	for _, segment := range segments {
		if !repoSegment.MatchString(segment) || segment == "." || segment == ".." {
			return "", errors.New("name the repository as owner/name")
		}
	}
	return strings.Join(segments, "/"), nil
}

// CleanPath checks a path inside a repository and returns it without
// leading or trailing slashes; "" is the root folder.
func CleanPath(typed string) (string, error) {
	path := strings.Trim(strings.TrimSpace(typed), "/")
	if path == "" {
		return "", nil
	}
	if len(path) > 400 {
		return "", errors.New("the path is too long")
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, "\\\x00") {
			return "", errors.New("the path must name a file or folder inside the repository")
		}
		for _, r := range segment {
			if r < 0x20 || r == 0x7f {
				return "", errors.New("the path must name a file or folder inside the repository")
			}
		}
	}
	return path, nil
}

var refPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// CleanRef checks the name of a branch or tag; "" is the default branch.
func CleanRef(typed string) (string, error) {
	ref := strings.TrimSpace(typed)
	if ref == "" {
		return "", nil
	}
	if !refPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.HasPrefix(ref, "-") ||
		strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") {
		return "", errors.New("that is not the name of a branch or tag")
	}
	return ref, nil
}

// escapePath escapes every segment of a path for use in an address.
func escapePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// joinPath puts a file name below a folder.
func joinPath(folder, name string) string {
	if folder == "" {
		return name
	}
	return folder + "/" + name
}

// firstLine returns the first line of a text.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}
