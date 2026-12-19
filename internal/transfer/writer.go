package transfer

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Blobs opens stored content by its hash (see storage.Store.Open).
type Blobs interface {
	Open(hash string) (*os.File, error)
}

// writer adds members to a ZIP stream, each content only once.
type writer struct {
	zw    *zip.Writer
	blobs Blobs
	when  time.Time
	added map[string]bool
}

func newWriter(w io.Writer, blobs Blobs, when time.Time) *writer {
	return &writer{zw: zip.NewWriter(w), blobs: blobs, when: when, added: map[string]bool{}}
}

// create starts a member. Stored files are mostly compressed already
// (archives, pictures), so they are stored as they are; text compresses.
func (w *writer) create(name string, compress bool) (io.Writer, error) {
	method := zip.Store
	if compress {
		method = zip.Deflate
	}
	return w.zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: w.when})
}

func (w *writer) json(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	out, err := w.create(name, true)
	if err != nil {
		return fmt.Errorf("add %s: %w", name, err)
	}
	if _, err := out.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// blob copies stored content into the member name, once.
func (w *writer) blob(name, hash string, compress bool) error {
	if w.added[name] {
		return nil
	}
	w.added[name] = true
	f, err := w.blobs.Open(hash)
	if err != nil {
		return fmt.Errorf("open content %s: %w", hash, err)
	}
	defer f.Close()
	out, err := w.create(name, compress)
	if err != nil {
		return fmt.Errorf("add %s: %w", name, err)
	}
	if _, err := io.Copy(out, f); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// text writes a text body into the member name, once.
func (w *writer) text(name, body string) error {
	if w.added[name] {
		return nil
	}
	w.added[name] = true
	out, err := w.create(name, true)
	if err != nil {
		return fmt.Errorf("add %s: %w", name, err)
	}
	if _, err := io.Copy(out, strings.NewReader(body)); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

func (w *writer) close() error {
	if err := w.zw.Close(); err != nil {
		return fmt.Errorf("finish archive: %w", err)
	}
	return nil
}
