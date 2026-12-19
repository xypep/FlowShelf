// Package static embeds and serves the frontend assets (CSS, JS, icons).
package static

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed css js
var files embed.FS

// Prefix is the URL path under which assets are served.
const Prefix = "/static/"

// versions maps an asset name ("css/base.css") to a short content hash.
var versions = buildVersions()

func buildVersions() map[string]string {
	out := map[string]string{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[name] = hex.EncodeToString(sum[:6])
		return nil
	})
	if err != nil {
		panic("static: cannot index embedded assets: " + err.Error())
	}
	return out
}

// URL returns the versioned URL of an asset, e.g. "/static/css/base.css?v=1a2b3c".
// The version changes with the file content, so responses can be cached forever.
// It panics for unknown assets: that is a programming error caught by any page test.
func URL(name string) string {
	version, ok := versions[name]
	if !ok {
		panic("static: unknown asset " + name)
	}
	return Prefix + name + "?v=" + version
}

// Handler serves the embedded assets. Requests carrying the current version
// get a one-year immutable cache header; others must revalidate via ETag.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), Prefix)
		version, ok := versions[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, err := files.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		etag := `"` + version + `"`
		header := w.Header()
		header.Set("ETag", etag)
		if r.URL.Query().Get("v") == version {
			header.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			header.Set("Cache-Control", "no-cache")
		}
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if ctype := mime.TypeByExtension(path.Ext(name)); ctype != "" {
			header.Set("Content-Type", ctype)
		}
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(data)
	})
}
