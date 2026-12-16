// Package youtube recognises YouTube links and keeps local copies of video
// thumbnails. FlowShelf never embeds a player and never lets the visitor's
// browser talk to YouTube while a page loads: a video is a link with a
// picture that this server fetched once.
package youtube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ValidID reports whether id has the shape of a YouTube video ID.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// hosts that serve YouTube videos, without a leading "www." or "m.".
var hosts = map[string]bool{
	"youtube.com": true, "music.youtube.com": true, "youtube-nocookie.com": true, "youtu.be": true,
}

// pathPrefixes are the URL shapes that carry the video ID in the path.
var pathPrefixes = []string{"/shorts/", "/embed/", "/live/", "/v/"}

// ParseID extracts the video ID from a YouTube link as people copy it from
// the address bar or the share dialog.
func ParseID(link string) (string, bool) {
	link = strings.TrimSpace(link)
	if link == "" {
		return "", false
	}
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.")
	if !hosts[host] {
		return "", false
	}
	id := ""
	switch {
	case host == "youtu.be":
		id = strings.Trim(u.Path, "/")
	case u.Path == "/watch":
		id = u.Query().Get("v")
	default:
		for _, prefix := range pathPrefixes {
			if rest, ok := strings.CutPrefix(u.Path, prefix); ok {
				id = strings.Trim(rest, "/")
				break
			}
		}
	}
	if !ValidID(id) {
		return "", false
	}
	return id, true
}

// WatchURL is the link to the video on YouTube.
func WatchURL(id string) string { return "https://www.youtube.com/watch?v=" + id }

const (
	// DefaultSource is where YouTube serves thumbnails.
	DefaultSource = "https://i.ytimg.com"
	// maxThumbnailBytes bounds what is read and stored per picture.
	maxThumbnailBytes = 2 << 20
	fetchTimeout      = 15 * time.Second
)

// variants are tried in order: the large 16:9 picture exists only for newer
// videos, the small one always.
var variants = []string{"maxresdefault.jpg", "mqdefault.jpg"}

// ErrDisabled is returned by Fetch when no source is configured.
var ErrDisabled = errors.New("thumbnail fetching is disabled")

// Thumbnails stores one JPEG per video below a directory.
type Thumbnails struct {
	dir    string
	source string
	client *http.Client
}

// NewThumbnails keeps pictures in dir and fetches them from source
// (DefaultSource in production, a test server in tests). An empty source
// switches fetching off; pictures already stored are still served.
func NewThumbnails(dir, source string) *Thumbnails {
	return &Thumbnails{
		dir:    dir,
		source: strings.TrimRight(source, "/"),
		client: &http.Client{
			Timeout: fetchTimeout,
			// The address is fixed; a redirect elsewhere is not followed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Path returns where the picture of a video is (or would be) stored.
func (t *Thumbnails) Path(id string) string { return filepath.Join(t.dir, id+".jpg") }

// Has reports whether a picture for the video is stored.
func (t *Thumbnails) Has(id string) bool {
	if !ValidID(id) {
		return false
	}
	info, err := os.Stat(t.Path(id))
	return err == nil && info.Mode().IsRegular()
}

// Fetch downloads the picture of a video unless it is already stored.
func (t *Thumbnails) Fetch(ctx context.Context, id string) error {
	if !ValidID(id) {
		return fmt.Errorf("invalid video id %q", id)
	}
	if t.Has(id) {
		return nil
	}
	if t.source == "" {
		return ErrDisabled
	}
	if err := os.MkdirAll(t.dir, 0o750); err != nil {
		return fmt.Errorf("create thumbnail directory: %w", err)
	}
	var lastErr error
	for _, variant := range variants {
		data, err := t.download(ctx, t.source+"/vi/"+id+"/"+variant)
		if err != nil {
			lastErr = err
			continue
		}
		return t.store(id, data)
	}
	return fmt.Errorf("fetch thumbnail of %s: %w", id, lastErr)
}

func (t *Thumbnails) download(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxThumbnailBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxThumbnailBytes {
		return nil, errors.New("picture is too large")
	}
	// Only a real JPEG is stored, whatever the server claims to send.
	if http.DetectContentType(data) != "image/jpeg" {
		return nil, errors.New("not a JPEG picture")
	}
	return data, nil
}

// store writes the picture next to its final place and renames it, so a
// reader never sees half a file.
func (t *Thumbnails) store(id string, data []byte) error {
	tmp, err := os.CreateTemp(t.dir, id+".*.tmp")
	if err != nil {
		return fmt.Errorf("store thumbnail: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("store thumbnail: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("store thumbnail: %w", err)
	}
	if err := os.Rename(tmp.Name(), t.Path(id)); err != nil {
		return fmt.Errorf("store thumbnail: %w", err)
	}
	return nil
}

// Remove deletes the stored picture of a video, if any.
func (t *Thumbnails) Remove(id string) error {
	if !ValidID(id) {
		return nil
	}
	if err := os.Remove(t.Path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove thumbnail: %w", err)
	}
	return nil
}

// Stored lists the video IDs that have a picture on disk.
func (t *Thumbnails) Stored() ([]string, error) {
	entries, err := os.ReadDir(t.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list thumbnails: %w", err)
	}
	var ids []string
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name(), ".jpg"); ok && ValidID(id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
