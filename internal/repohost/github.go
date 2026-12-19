package repohost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// github talks to GitHub: github.com or a GitHub Enterprise Server.
type github struct {
	*client
	api string
}

func newGitHub(c *client, base string) *github {
	api := base + "/api/v3" // GitHub Enterprise Server
	if u, err := url.Parse(base); err == nil && strings.EqualFold(u.Hostname(), "github.com") {
		api = "https://api.github.com"
		c.host = "api.github.com"
	}
	c.headers["Accept"] = "application/vnd.github+json"
	c.headers["X-GitHub-Api-Version"] = "2022-11-28"
	return &github{client: c, api: api}
}

func (g *github) setToken(token string) {
	if token != "" {
		g.authorization = "Bearer " + token
	}
}

func (g *github) repo(repo string) string { return g.api + "/repos/" + escapePath(repo) }

func (g *github) Info(ctx context.Context, repo string) (Info, error) {
	var doc struct {
		Name          string `json:"name"`
		Description   string `json:"description"`
		HTMLURL       string `json:"html_url"`
		DefaultBranch string `json:"default_branch"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
		License *struct {
			SPDX string `json:"spdx_id"`
		} `json:"license"`
	}
	if _, err := g.json(ctx, g.repo(repo), "", &doc); err != nil {
		return Info{}, err
	}
	info := Info{Name: doc.Name, Owner: doc.Owner.Login, Description: doc.Description, URL: doc.HTMLURL, DefaultBranch: doc.DefaultBranch}
	if doc.License != nil && doc.License.SPDX != "NOASSERTION" {
		info.License = doc.License.SPDX
	}
	return info, nil
}

// hubRelease is a release as GitHub and Gitea describe it.
type hubRelease struct {
	ID          int64     `json:"id"`
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	ZipballURL  string    `json:"zipball_url"`
	Assets      []struct {
		ID          int64  `json:"id"`
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		URL         string `json:"url"`
		DownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func (r hubRelease) release() Release {
	return Release{
		ID: strconv.FormatInt(r.ID, 10), Tag: r.TagName, Title: r.Name, Notes: r.Body, URL: r.HTMLURL, PublishedAt: r.PublishedAt,
	}
}

// sourceArchive is the file a release without attachments carries.
func sourceArchive(repo, tag, location string) File {
	name := repo
	if at := strings.LastIndex(repo, "/"); at >= 0 {
		name = repo[at+1:]
	}
	return File{Name: name + "-" + strings.ReplaceAll(tag, "/", "-") + ".zip", Size: -1, location: location}
}

func (g *github) LatestRelease(ctx context.Context, repo, etag string) (Release, string, error) {
	var doc hubRelease
	newTag, err := g.json(ctx, g.repo(repo)+"/releases/latest", etag, &doc)
	if err != nil {
		return Release{}, "", noRelease(err)
	}
	out := doc.release()
	for _, asset := range doc.Assets {
		// The API address of an attachment also works for private
		// repositories; the one for browsers does not take a token.
		out.Files = append(out.Files, File{Name: asset.Name, Size: asset.Size, location: asset.URL, accept: "application/octet-stream"})
	}
	if len(out.Files) == 0 && doc.ZipballURL != "" {
		out.Files = []File{sourceArchive(repo, doc.TagName, doc.ZipballURL)}
	}
	return out, newTag, nil
}

// noRelease reads "not found" for the latest release as "none published":
// whether the repository exists was settled when the sync was set up.
func noRelease(err error) error {
	if errors.Is(err, ErrNotFound) {
		return ErrNoRelease
	}
	return err
}

// hubCommit is a commit in a list of GitHub or Gitea.
type hubCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
	} `json:"commit"`
}

// hubContent is a file or folder entry of GitHub or Gitea.
type hubContent struct {
	Name string `json:"name"`
	Path string `json:"path"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
	Type string `json:"type"`
}

// decodeContents reads the answer for a path: a list for a folder, a
// single object for a file.
func decodeContents(raw json.RawMessage) ([]hubContent, error) {
	var list []hubContent
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var one hubContent
	if err := json.Unmarshal(raw, &one); err != nil {
		return nil, err
	}
	return []hubContent{one}, nil
}

func (g *github) Files(ctx context.Context, repo, ref, path, etag string) (Snapshot, string, error) {
	var commits []hubCommit
	newTag, err := g.json(ctx, withQuery(g.repo(repo)+"/commits", "per_page", "1", "sha", ref, "path", path), etag, &commits)
	if err != nil {
		return Snapshot{}, "", err
	}
	if len(commits) == 0 {
		return Snapshot{}, "", ErrNotFound
	}
	snap := Snapshot{Commit: commits[0].SHA, Message: commits[0].Commit.Message}
	var raw json.RawMessage
	if _, err := g.json(ctx, withQuery(g.contents(repo, path), "ref", snap.Commit), "", &raw); err != nil {
		return Snapshot{}, "", err
	}
	entries, err := decodeContents(raw)
	if err != nil {
		return Snapshot{}, "", err
	}
	for _, entry := range entries {
		if entry.Type != "file" {
			continue
		}
		snap.Files = append(snap.Files, File{
			Name: entry.Name, Size: entry.Size, SHA: entry.SHA,
			location: withQuery(g.contents(repo, entry.Path), "ref", snap.Commit), accept: "application/vnd.github.raw+json",
		})
	}
	return snap, newTag, nil
}

func (g *github) contents(repo, path string) string {
	if path == "" {
		return g.repo(repo) + "/contents"
	}
	return g.repo(repo) + "/contents/" + escapePath(path)
}

func (g *github) Open(ctx context.Context, file File) (io.ReadCloser, int64, error) {
	return g.open(ctx, file)
}
