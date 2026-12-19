package templates

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestFormatDay(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	for unix, want := range map[int64]string{
		0: "–",
		time.Date(2026, time.November, 2, 9, 0, 0, 0, time.UTC).Unix():   "Nov 2",
		time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC).Unix():    "Jan 1",
		time.Date(2025, time.December, 31, 23, 0, 0, 0, time.UTC).Unix(): "Dec 2025",
	} {
		if got := FormatDay(unix, now); got != want {
			t.Errorf("FormatDay(%d) = %q, want %q", unix, got, want)
		}
	}
}

func TestEntryPictureURL(t *testing.T) {
	for number, want := range map[int]string{0: "/e/7", 1: "/e/7", 2: "/e/7?picture=2", 12: "/e/7?picture=12"} {
		if got := EntryPictureURL(7, number); got != want {
			t.Errorf("EntryPictureURL(7, %d) = %q, want %q", number, got, want)
		}
	}
}

// The large button fetches the one file of the current version, or the
// whole version as a ZIP when it holds more (7.0c).
func TestEntryViewDownload(t *testing.T) {
	one := EntryVersion{Label: "v2", Current: true, Files: []EntryFile{{Name: "a.zip", Size: 2048, URL: "/e/1/files/1/a.zip"}}}
	two := EntryVersion{ID: 5, Label: "v1", Size: 3072, Files: []EntryFile{{Name: "a.zip"}, {Name: "b.zip"}}}
	empty := EntryVersion{Label: "v0"}

	want := DownloadButton{URL: "/e/1/files/1/a.zip", Label: "Download v2", Note: "a.zip · 2 KB"}
	if got := (EntryView{ID: 1, Versions: []EntryVersion{one, two}}).Download(); got == nil || *got != want {
		t.Errorf("one file: download = %+v", got)
	}
	two.Current = true
	want = DownloadButton{URL: "/e/1/versions/5/zip", Label: "Download v1 (ZIP)", Note: "2 files · 3 KB"}
	if got := (EntryView{ID: 1, Versions: []EntryVersion{two, one}}).Download(); got == nil || *got != want {
		t.Errorf("several files: download = %+v", got)
	}
	texts := EntryVersion{ID: 6, Label: "v3", Current: true, Size: 1024, Files: one.Files, Texts: []EntryTextLink{{Name: "Base", Size: 1024}}}
	want = DownloadButton{URL: "/e/1/versions/6/zip", Label: "Download v3 (ZIP)", Note: "1 file · 1 text · 2 KB"}
	if got := (EntryView{ID: 1, Versions: []EntryVersion{texts}}).Download(); got == nil || *got != want {
		t.Errorf("file and text: download = %+v", got)
	}
	for name, view := range map[string]EntryView{
		"no files": {Versions: []EntryVersion{empty}}, "no version": {},
	} {
		if got := view.Download(); got != nil {
			t.Errorf("%s: download = %+v, want none", name, got)
		}
	}
	if !two.Open() || one.Open() || (EntryVersion{Files: two.Files}).Open() {
		t.Error("only a current version with several files starts unfolded")
	}
	if (EntryView{Versions: []EntryVersion{empty}}).HasFiles() || !(EntryView{Versions: []EntryVersion{empty, one}}).HasFiles() {
		t.Error("HasFiles should look at every version")
	}
}

func TestEntryViewStats(t *testing.T) {
	created := time.Now().UTC()
	stats := EntryView{Views: 3120, Downloads: 86, Favorites: 1204, CreatedAt: created.Unix()}.Stats()
	if len(stats) != 4 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats[0] != (EntryStat{Label: "Views", Value: "3.1k", Title: "3120"}) || stats[1] != (EntryStat{Label: "Downloads", Value: "86"}) {
		t.Errorf("views and downloads = %+v, %+v", stats[0], stats[1])
	}
	// The number of favourites has a name: the favourite button replaces it.
	if stats[2] != (EntryStat{Label: "Favorites", Value: "1.2k", Title: "1204", ID: FavoriteCountID}) {
		t.Errorf("favorites = %+v", stats[2])
	}
	if stats[3].Label != "Created" || stats[3].Value != created.Format("Jan 2") || stats[3].Title != created.Format("Jan 2, 2006") {
		t.Errorf("created = %+v", stats[3])
	}
}

func TestEntryGalleryStrip(t *testing.T) {
	picture := &Picture{}
	thumb := GalleryThumb{Number: 1}
	for name, c := range map[string]struct {
		gallery    EntryGallery
		any, strip bool
	}{
		"nothing":           {EntryGallery{}, false, false},
		"one picture":       {EntryGallery{Main: picture, Thumbs: []GalleryThumb{thumb}}, true, false},
		"two pictures":      {EntryGallery{Main: picture, Thumbs: []GalleryThumb{thumb, thumb}}, true, true},
		"picture and video": {EntryGallery{Main: picture, Thumbs: []GalleryThumb{thumb}, Videos: []EntryVideo{{}}}, true, true},
		"videos only":       {EntryGallery{Videos: []EntryVideo{{}, {}}}, true, false},
	} {
		if c.gallery.Any() != c.any || c.gallery.Strip() != c.strip {
			t.Errorf("%s: any %v, strip %v", name, c.gallery.Any(), c.gallery.Strip())
		}
	}
	if (GalleryThumb{Number: 3}).ID() != "gallery-thumb-3" {
		t.Error("thumbnails need a stable ID")
	}
}

// The download box says where a synced entry comes from, and nothing
// about syncing for an entry that was uploaded by hand.
func TestDownloadBoxSyncHint(t *testing.T) {
	render := func(v EntryView) string {
		t.Helper()
		var b strings.Builder
		if err := downloadBox(Page{}, v).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	checked := time.Now().Add(-2 * time.Hour).Unix()
	html := render(EntryView{Title: "Bus", OwnerName: "lumen", Sync: &EntrySync{Provider: "GitHub", Repository: "lumen/<b>bus", CheckedAt: checked}})
	if !strings.Contains(html, `<p class="sync-hint">`) || !strings.Contains(html, "Synced from GitHub · lumen/&lt;b&gt;bus · checked 2 h ago") {
		t.Errorf("sync hint = %s", html)
	}
	if line := (EntrySync{Provider: "Forgejo", Repository: "a/b"}).Line(); line != "Synced from Forgejo · a/b · not checked yet" {
		t.Errorf("line before the first check = %q", line)
	}
	if html := render(EntryView{Title: "Bus", OwnerName: "lumen"}); strings.Contains(html, "sync-hint") || strings.Contains(html, "Synced") {
		t.Error("an entry without a repository shows a sync hint")
	}
}

func TestEntryAxisShort(t *testing.T) {
	for label, want := range map[string]string{"Width": "W", "Height": "H", "Depth": "D", "": ""} {
		if got := (EntryAxis{Label: label}).Short(); got != want {
			t.Errorf("Short(%q) = %q, want %q", label, got, want)
		}
	}
}
