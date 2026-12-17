package repohost

import (
	"context"
	"errors"
	"io"
	"net/url"
	"path"
	"strings"
	"time"
)

// gitlab talks to GitLab: gitlab.com or a self-managed instance.
type gitlab struct {
	*client
	api string
}

func newGitLab(c *client, base string) *gitlab {
	c.headers["Accept"] = "application/json"
	return &gitlab{client: c, api: base + "/api/v4"}
}

func (g *gitlab) setToken(token string) {
	if token != "" {
		g.authorization = "Bearer " + token
	}
}

// project addresses a project; GitLab wants its whole path as one segment.
func (g *gitlab) project(repo string) string { return g.api + "/projects/" + url.PathEscape(repo) }

func (g *gitlab) Info(ctx context.Context, repo string) (Info, error) {
	var doc struct {
		Name          string `json:"name"`
		Path          string `json:"path"`
		Description   string `json:"description"`
		WebURL        string `json:"web_url"`
		DefaultBranch string `json:"default_branch"`
		Namespace     struct {
			FullPath string `json:"full_path"`
		} `json:"namespace"`
		License *struct {
			Key string `json:"key"`
		} `json:"license"`
	}
	if _, err := g.json(ctx, g.project(repo)+"?license=true", "", &doc); err != nil {
		return Info{}, err
	}
	info := Info{Name: doc.Name, Owner: doc.Namespace.FullPath, Description: doc.Description, URL: doc.WebURL, DefaultBranch: doc.DefaultBranch}
	if doc.License != nil {
		info.License = doc.License.Key
	}
	return info, nil
}

func (g *gitlab) LatestRelease(ctx context.Context, repo, etag string) (Release, string, error) {
	var doc struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		Description string    `json:"description"`
		ReleasedAt  time.Time `json:"released_at"`
		Links       struct {
			Self string `json:"self"`
		} `json:"_links"`
		Assets struct {
			Sources []struct {
				Format string `json:"format"`
				URL    string `json:"url"`
			} `json:"sources"`
			Links []struct {
				Name      string `json:"name"`
				URL       string `json:"url"`
				DirectURL string `json:"direct_asset_url"`
			} `json:"links"`
		} `json:"assets"`
	}
	newTag, err := g.json(ctx, g.project(repo)+"/releases/permalink/latest", etag, &doc)
	if err != nil {
		return Release{}, "", noRelease(err)
	}
	// GitLab numbers releases by their tag.
	out := Release{ID: doc.TagName, Tag: doc.TagName, Title: doc.Name, Notes: doc.Description, URL: doc.Links.Self, PublishedAt: doc.ReleasedAt}
	for _, link := range doc.Assets.Links {
		location := link.DirectURL
		if location == "" {
			location = link.URL
		}
		out.Files = append(out.Files, File{Name: linkName(link.Name, link.URL), Size: -1, location: location})
	}
	if len(out.Files) == 0 {
		for _, source := range doc.Assets.Sources {
			if source.Format == "zip" {
				out.Files = []File{sourceArchive(repo, doc.TagName, source.URL)}
			}
		}
	}
	return out, newTag, nil
}

// linkName picks the file name of a release link: the last part of its
// address when that looks like a file, otherwise what the author called it.
func linkName(name, address string) string {
	if u, err := url.Parse(address); err == nil {
		if base := path.Base(u.Path); strings.Contains(base, ".") && base != "." && base != ".." {
			return base
		}
	}
	return name
}

func (g *gitlab) Files(ctx context.Context, repo, ref, folder, etag string) (Snapshot, string, error) {
	var commits []struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	newTag, err := g.json(ctx, withQuery(g.project(repo)+"/repository/commits", "per_page", "1", "ref_name", ref, "path", folder), etag, &commits)
	if err != nil {
		return Snapshot{}, "", err
	}
	if len(commits) == 0 {
		return Snapshot{}, "", ErrNotFound
	}
	snap := Snapshot{Commit: commits[0].ID, Message: commits[0].Message}
	var tree []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
		Path string `json:"path"`
	}
	res, err := g.request(ctx, withQuery(g.project(repo)+"/repository/tree", "per_page", "100", "ref", snap.Commit, "path", folder), nil)
	switch {
	case errors.Is(err, ErrNotFound): // the path may be a file
	case err != nil:
		return Snapshot{}, "", err
	default:
		more := res.Header.Get("X-Next-Page") != ""
		err := decodeBody(res.Body, &tree)
		if err != nil {
			return Snapshot{}, "", err
		}
		if more {
			return Snapshot{}, "", ErrTooManyFiles
		}
	}
	for _, entry := range tree {
		if entry.Type == "blob" {
			snap.Files = append(snap.Files, File{Name: entry.Name, Size: -1, SHA: entry.ID, location: g.raw(repo, entry.Path, snap.Commit)})
		}
	}
	if len(tree) > 0 || folder == "" {
		return snap, newTag, nil
	}
	// Not a folder: ask for the file of that name.
	var file struct {
		FileName string `json:"file_name"`
		Size     int64  `json:"size"`
		BlobID   string `json:"blob_id"`
	}
	if _, err := g.json(ctx, withQuery(g.project(repo)+"/repository/files/"+url.PathEscape(folder), "ref", snap.Commit), "", &file); err != nil {
		return Snapshot{}, "", err
	}
	snap.Files = []File{{Name: file.FileName, Size: file.Size, SHA: file.BlobID, location: g.raw(repo, folder, snap.Commit)}}
	return snap, newTag, nil
}

func (g *gitlab) raw(repo, file, commit string) string {
	return withQuery(g.project(repo)+"/repository/files/"+url.PathEscape(file)+"/raw", "ref", commit)
}

func (g *gitlab) Open(ctx context.Context, file File) (io.ReadCloser, int64, error) {
	return g.open(ctx, file)
}
