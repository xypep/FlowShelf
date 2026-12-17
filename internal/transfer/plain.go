package transfer

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

// PlainFile is one member of a plain download: stored content (Hash) or
// a text (Body).
type PlainFile struct {
	Name string
	Hash string
	Body string
	// Text marks a text content; Body is used instead of Hash.
	Text bool
}

// WritePlain streams files as a plain ZIP for people, without a manifest:
// what "Download v2 (ZIP)" hands out. Names stay as they are; one that
// appears twice gets a number ("notes (2).txt").
func WritePlain(ctx context.Context, w io.Writer, blobs Blobs, when time.Time, files []PlainFile) error {
	zw := newWriter(w, blobs, when)
	taken := map[string]bool{}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := uniqueName(f.Name, taken)
		var err error
		if f.Text {
			err = zw.text(name, f.Body)
		} else {
			err = zw.blob(name, f.Hash, false)
		}
		if err != nil {
			return err
		}
	}
	return zw.close()
}

func uniqueName(name string, taken map[string]bool) string {
	// A member name is a path to unpacking tools: no folders, no way up.
	name = strings.NewReplacer("/", "_", "\\", "_").Replace(name)
	if name == "" {
		name = "file"
	}
	candidate := name
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 2; taken[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
	taken[strings.ToLower(candidate)] = true
	return candidate
}
