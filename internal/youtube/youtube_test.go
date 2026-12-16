package youtube

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseID(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	good := []string{
		"https://www.youtube.com/watch?v=" + id,
		"https://youtube.com/watch?v=" + id + "&t=42s",
		"https://www.youtube.com/watch?feature=share&v=" + id,
		"http://m.youtube.com/watch?v=" + id,
		"https://music.youtube.com/watch?v=" + id,
		"https://youtu.be/" + id,
		"https://youtu.be/" + id + "?si=abc",
		"youtu.be/" + id,
		"www.youtube.com/watch?v=" + id,
		"https://www.youtube.com/shorts/" + id,
		"https://www.youtube.com/embed/" + id,
		"https://www.youtube-nocookie.com/embed/" + id,
		"https://www.youtube.com/live/" + id + "?feature=share",
		"  https://WWW.YouTube.com/watch?v=" + id + "  ",
	}
	for _, link := range good {
		if got, ok := ParseID(link); !ok || got != id {
			t.Errorf("ParseID(%q) = %q, %v", link, got, ok)
		}
	}
	bad := []string{
		"", "not a link", "https://example.com/watch?v=" + id,
		"https://youtube.com.evil.example/watch?v=" + id,
		"https://evil.example/?u=https://youtu.be/" + id,
		"https://www.youtube.com/watch?v=short", "https://www.youtube.com/watch?v=" + id + "x",
		"https://www.youtube.com/watch", "https://www.youtube.com/playlist?list=PL123",
		"https://www.youtube.com/@channel", "https://youtu.be/", "https://youtu.be/../etc/passwd",
		"javascript:alert(1)//youtube.com/watch?v=" + id, "ftp://youtube.com/watch?v=" + id,
		"https://user:pw@youtube.com/watch?v=" + id,
		"https://www.youtube.com/watch?v=<script>al",
	}
	for _, link := range bad {
		if got, ok := ParseID(link); ok {
			t.Errorf("ParseID(%q) accepted as %q", link, got)
		}
	}
	if got := WatchURL(id); got != "https://www.youtube.com/watch?v="+id {
		t.Errorf("WatchURL = %s", got)
	}
}

// jpeg is the smallest thing DetectContentType recognises as a JPEG.
var jpeg = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("JFIF picture data")...)

func TestFetchStoresThePictureOnce(t *testing.T) {
	var requests atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/vi/dQw4w9WgXcQ/maxresdefault.jpg" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(jpeg)
	}))
	defer source.Close()
	thumbs := NewThumbnails(t.TempDir(), source.URL)

	if thumbs.Has("dQw4w9WgXcQ") {
		t.Fatal("picture exists before fetching")
	}
	for range 2 {
		if err := thumbs.Fetch(context.Background(), "dQw4w9WgXcQ"); err != nil {
			t.Fatal(err)
		}
	}
	if !thumbs.Has("dQw4w9WgXcQ") {
		t.Fatal("picture is not stored")
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("source asked %d times, want once", got)
	}
	data, err := os.ReadFile(thumbs.Path("dQw4w9WgXcQ"))
	if err != nil || string(data) != string(jpeg) {
		t.Errorf("stored picture differs: %v", err)
	}
	stored, err := thumbs.Stored()
	if err != nil || len(stored) != 1 || stored[0] != "dQw4w9WgXcQ" {
		t.Errorf("Stored = %v, %v", stored, err)
	}
	if err := thumbs.Remove("dQw4w9WgXcQ"); err != nil || thumbs.Has("dQw4w9WgXcQ") {
		t.Errorf("Remove left the picture: %v", err)
	}
}

func TestFetchFallsBackToTheSmallPicture(t *testing.T) {
	var paths []string
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/mqdefault.jpg") {
			_, _ = w.Write(jpeg)
			return
		}
		http.NotFound(w, r)
	}))
	defer source.Close()
	thumbs := NewThumbnails(t.TempDir(), source.URL)
	if err := thumbs.Fetch(context.Background(), "abcdefghijk"); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || !thumbs.Has("abcdefghijk") {
		t.Errorf("requests = %v, stored = %v", paths, thumbs.Has("abcdefghijk"))
	}
}

func TestFetchRejectsWhatIsNotAPicture(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"html": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html><script>alert(1)</script>"))
		},
		"svg": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
		},
		"too big": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(append(jpeg, make([]byte, maxThumbnailBytes)...))
		},
		"error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://127.0.0.1:1/secret", http.StatusFound)
		},
	}
	for name, handler := range cases {
		source := httptest.NewServer(handler)
		thumbs := NewThumbnails(t.TempDir(), source.URL)
		if err := thumbs.Fetch(context.Background(), "abcdefghijk"); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if thumbs.Has("abcdefghijk") {
			t.Errorf("%s: something was stored", name)
		}
		if left, _ := os.ReadDir(thumbs.dir); len(left) != 0 {
			t.Errorf("%s: %d files left behind", name, len(left))
		}
		source.Close()
	}
}

func TestFetchNeedsAValidIDAndASource(t *testing.T) {
	thumbs := NewThumbnails(t.TempDir(), "")
	if err := thumbs.Fetch(context.Background(), "abcdefghijk"); !errors.Is(err, ErrDisabled) {
		t.Errorf("without source: %v, want ErrDisabled", err)
	}
	for _, id := range []string{"", "../../etc/pw", "abc", "abcdefghijk/.."} {
		if err := thumbs.Fetch(context.Background(), id); err == nil || errors.Is(err, ErrDisabled) {
			t.Errorf("Fetch(%q) = %v, want an invalid-id error", id, err)
		}
		if thumbs.Has(id) {
			t.Errorf("Has(%q) = true", id)
		}
	}
}
