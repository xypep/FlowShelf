package repohost

import (
	"context"
	"encoding/json"
	"io"
)

// gitea talks to Forgejo and Gitea, whose API follows GitHub's closely.
type gitea struct {
	*client
	api string
}

func newGitea(c *client, base string) *gitea {
	c.headers["Accept"] = "application/json"
	return &gitea{client: c, api: base + "/api/v1"}
}

func (g *gitea) setToken(token string) {
	if token != "" {
		g.authorization = "token " + token
	}
}

func (g *gitea) repo(repo string) string { return g.api + "/repos/" + escapePath(repo) }

func (g *gitea) Info(ctx context.Context, repo string) (Info, error) {
	var doc struct {
		Name          string `json:"name"`
		Description   string `json:"description"`
		HTMLURL       string `json:"html_url"`
		DefaultBranch string `json:"default_branch"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
		Licenses []string `json:"licenses"`
	}
	if _, err := g.json(ctx, g.repo(repo), "", &doc); err != nil {
		return Info{}, err
	}
	info := Info{Name: doc.Name, Owner: doc.Owner.Login, Description: doc.Description, URL: doc.HTMLURL, DefaultBranch: doc.DefaultBranch}
	if len(doc.Licenses) == 1 {
		info.License = doc.Licenses[0]
	}
	return info, nil
}

func (g *gitea) LatestRelease(ctx context.Context, repo, etag string) (Release, string, error) {
	var doc hubRelease
	newTag, err := g.json(ctx, g.repo(repo)+"/releases/latest", etag, &doc)
	if err != nil {
		return Release{}, "", noRelease(err)
	}
	out := doc.release()
	for _, asset := range doc.Assets {
		out.Files = append(out.Files, File{Name: asset.Name, Size: asset.Size, location: asset.DownloadURL})
	}
	if len(out.Files) == 0 && doc.ZipballURL != "" {
		out.Files = []File{sourceArchive(repo, doc.TagName, doc.ZipballURL)}
	}
	return out, newTag, nil
}

func (g *gitea) Files(ctx context.Context, repo, ref, path, etag string) (Snapshot, string, error) {
	var commits []hubCommit
	list := withQuery(g.repo(repo)+"/commits", "limit", "1", "sha", ref, "path", path, "stat", "false", "verification", "false", "files", "false")
	newTag, err := g.json(ctx, list, etag, &commits)
	if err != nil {
		return Snapshot{}, "", err
	}
	if len(commits) == 0 {
		return Snapshot{}, "", ErrNotFound
	}
	snap := Snapshot{Commit: commits[0].SHA, Message: commits[0].Commit.Message}
	contents := g.repo(repo) + "/contents"
	if path != "" {
		contents += "/" + escapePath(path)
	}
	var raw json.RawMessage
	if _, err := g.json(ctx, withQuery(contents, "ref", snap.Commit), "", &raw); err != nil {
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
			location: withQuery(g.repo(repo)+"/raw/"+escapePath(entry.Path), "ref", snap.Commit),
		})
	}
	return snap, newTag, nil
}

func (g *gitea) Open(ctx context.Context, file File) (io.ReadCloser, int64, error) {
	return g.open(ctx, file)
}
