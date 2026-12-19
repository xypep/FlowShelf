package templates

import (
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
)

// EntryPictureParam names the picture the gallery of an entry page shows
// large; 1 is the cover and needs no parameter.
const EntryPictureParam = "picture"

// EntryPictureURL is the address of an entry page with picture number
// (starting at 1) shown large.
func EntryPictureURL(entryID int64, number int) string {
	if number <= 1 {
		return EntryURL(entryID)
	}
	return EntryURL(entryID) + "?" + EntryPictureParam + "=" + strconv.Itoa(number)
}

// gallerySizes tells browsers how wide the large picture of the gallery
// is: three fifths of the page beside the download box, the full width
// below 900px.
const gallerySizes = "(min-width: 1248px) 706px, (min-width: 900px) 58vw, 94vw"

// similarSizes is the width of the cover in the list of similar entries.
const similarSizes = "88px"

// GalleryThumb is a picture in the strip below the large one.
type GalleryThumb struct {
	// Number counts from 1 in the order of the pictures.
	Number  int
	Picture Picture
	// URL is the entry page with this picture shown large.
	URL string
	// Current marks the picture that is shown large right now.
	Current bool
}

// ID names the thumbnail, so the keyboard focus finds it again after the
// gallery was replaced.
func (t GalleryThumb) ID() string { return "gallery-thumb-" + strconv.Itoa(t.Number) }

// EntryVideo is a linked YouTube video.
type EntryVideo struct {
	URL string
	// Thumbnail is the address of the locally stored picture, "" while
	// there is none.
	Thumbnail string
}

// EntryGallery is what an entry has to look at: its pictures and the
// thumbnails of its linked videos.
type EntryGallery struct {
	// Main is the picture shown large, nil for an entry without pictures.
	// Number is its place among the pictures, starting at 1.
	Main   *Picture
	Number int
	Thumbs []GalleryThumb
	Videos []EntryVideo
}

// Any reports whether there is anything to show.
func (g EntryGallery) Any() bool { return g.Main != nil || len(g.Videos) > 0 }

// Strip reports whether the strip of thumbnails is needed: there is more
// to pick than the one picture that is shown large anyway.
func (g EntryGallery) Strip() bool { return g.Main != nil && len(g.Thumbs)+len(g.Videos) > 1 }

// EntryDetail is one line of the details list.
type EntryDetail struct {
	Label string
	Value string
	// URL turns the value into a link that leaves the site.
	URL string
}

// EntryTag is a tag of an entry with the listing of everything that
// carries it in the entry's category.
type EntryTag struct {
	Name string
	URL  string
}

// EntrySync says where the files of an entry come from when a repository
// keeps them up to date.
type EntrySync struct {
	// Provider is the name of the service ("GitHub"), Repository the
	// repository there ("owner/name").
	Provider   string
	Repository string
	// CheckedAt is the time of the last check; 0 before the first one.
	CheckedAt int64
	// Paused says sync is switched off for the whole instance.
	Paused bool
	// SettingsURL leads to the sync settings; "" for viewers who may not
	// change them. Problem is why the last check failed, for them alone.
	SettingsURL string
	Problem     string
}

// Line is the hint below the versions: "Synced from GitHub · owner/name ·
// checked 2 hours ago".
func (s EntrySync) Line() string {
	line := "Synced from " + s.Provider + " · " + s.Repository
	switch {
	case s.Paused:
		return line + " · paused"
	case s.CheckedAt == 0:
		return line + " · not checked yet"
	}
	return line + " · checked " + RelativeTime(s.CheckedAt, time.Now())
}

// SimilarEntry is an entry in the list beside the description.
type SimilarEntry struct {
	URL       string
	Title     string
	OwnerName string
	Views     int64
	// Picture is the cover, nil for an entry without pictures.
	Picture *Picture
}

// EntryStat is a figure in the bar of the download box.
type EntryStat struct {
	Label string
	Value string
	// Title spells out what Value shortens; "" when it is the same.
	Title string
	// ID names the figure when part of the page replaces it later.
	ID string
}

// EntryView is the data of an entry page.
type EntryView struct {
	ID        int64
	Title     string
	Crumbs    []Crumb
	OwnerName string
	UpdatedAt int64
	CreatedAt int64
	Views     int64
	Downloads int64
	// Favorites is the number of members who marked the entry.
	Favorites int64
	Badges    EntryBadges
	Gallery   EntryGallery
	// DescriptionHTML is sanitised, see package markdown.
	DescriptionHTML string
	Details         []EntryDetail
	Tags            []EntryTag
	// Texts are the text contents of the current version.
	Texts []EntryText
	// Versions are the versions of the entry, newest first. The first one
	// is the one people download.
	Versions []EntryVersion
	// Sync is nil for an entry that is not kept up to date from a
	// repository.
	Sync *EntrySync
	// SyncURL leads to the sync settings of the entry; "" for viewers who
	// may not change them.
	SyncURL string
	Similar []SimilarEntry
	// Comments is the thread below the entry.
	Comments CommentsView
	// Keep is nil for someone who cannot keep entries (no account).
	Keep *EntryKeep
	// Verify is nil for someone who may not verify this entry, Pin for
	// someone who may not pin it, Hide for someone who does not moderate.
	Verify *EntrySwitch
	Pin    *EntrySwitch
	Hide   *EntrySwitch
	// Hidden says that a moderator has taken the entry out of sight;
	// OwnHidden that the reader is its owner.
	Hidden    bool
	OwnHidden bool
	// CanReport offers the link to the report form.
	CanReport bool
	CanEdit   bool
	// CanDownload is false for visitors without an account on entries
	// whose owner did not allow downloads without one.
	CanDownload bool
}

// EntrySwitch is a mark of an entry that staff sets and removes with
// one button: verified (moderators) and pinned (admins).
type EntrySwitch struct {
	// ID names the button, so the focus finds it again after the page
	// was swapped.
	ID  string
	URL string
	// On says whether the entry carries the mark now.
	On bool
	// Set and Remove name what the button does in either state.
	Set, Remove string
	Icon        templ.Component
}

// HiddenNote says who still sees a hidden entry.
func (v EntryView) HiddenNote() string {
	if v.OwnHidden {
		return "Only you and the moderators can see this entry. You can still change or delete it; a moderator decides when it is shown again."
	}
	return "Only its owner and the moderators can see this entry."
}

// Label names what the button does.
func (s EntrySwitch) Label() string {
	if s.On {
		return s.Remove
	}
	return s.Set
}

// VerifyURL is where the verified mark of an entry is set and removed.
func VerifyURL(entryID int64) string { return EntryURL(entryID) + "/verify" }

// PinURL is where an entry is pinned to the home page and taken down.
func PinURL(entryID int64) string { return EntryURL(entryID) + "/pin" }

// VerifySwitch is the moderator's switch for the verified mark.
func VerifySwitch(entryID int64, on bool) *EntrySwitch {
	return &EntrySwitch{
		ID: "verify-button", URL: VerifyURL(entryID), On: on,
		Set: "Mark as verified", Remove: "Remove verified mark", Icon: IconVerified(),
	}
}

// PinSwitch is the admin's switch for the pin on the home page.
func PinSwitch(entryID int64, on bool) *EntrySwitch {
	return &EntrySwitch{
		ID: "pin-button", URL: PinURL(entryID), On: on,
		Set: "Pin to home page", Remove: "Unpin from home page", Icon: IconPin(),
	}
}

// Current is the version people download, nil when the entry has none.
func (v EntryView) Current() *EntryVersion {
	if len(v.Versions) == 0 {
		return nil
	}
	return &v.Versions[0]
}

// DownloadButton is the large button of the download box.
type DownloadButton struct {
	URL   string
	Label string
	// Note says what the button fetches: "a.zip · 2 KB".
	Note string
}

// Download is what the large button fetches: the file of the current
// version when that is all it holds, otherwise everything in it as one ZIP
// ("Download v2 (ZIP)"). The files stay listed one by one below. nil when
// there is no version or the current one is empty.
func (v EntryView) Download() *DownloadButton {
	current := v.Current()
	if current == nil || len(current.Files)+len(current.Texts) == 0 {
		return nil
	}
	if len(current.Files) == 1 && len(current.Texts) == 0 {
		f := current.Files[0]
		return &DownloadButton{URL: f.URL, Label: "Download " + current.Label, Note: f.ButtonNote()}
	}
	size := current.Size
	var parts []string
	if len(current.Files) > 0 {
		parts = append(parts, plural(len(current.Files), "file", "files"))
	}
	if len(current.Texts) > 0 {
		parts = append(parts, plural(len(current.Texts), "text", "texts"))
	}
	for _, t := range current.Texts {
		size += t.Size
	}
	parts = append(parts, FormatBytes(size))
	return &DownloadButton{
		URL: VersionZipURL(v.ID, current.ID), Label: "Download " + current.Label + " (ZIP)", Note: strings.Join(parts, " · "),
	}
}

// HasFiles reports whether any version of the entry has a file or a text.
func (v EntryView) HasFiles() bool {
	for _, version := range v.Versions {
		if len(version.Files) > 0 || len(version.Texts) > 0 {
			return true
		}
	}
	return false
}

// Stats are the figures of the bar in the download box.
func (v EntryView) Stats() []EntryStat {
	return []EntryStat{
		{Label: "Views", Value: FormatCount(v.Views), Title: exactCount(v.Views)},
		{Label: "Downloads", Value: FormatCount(v.Downloads), Title: exactCount(v.Downloads)},
		{Label: "Favorites", Value: FormatCount(v.Favorites), Title: exactCount(v.Favorites), ID: FavoriteCountID},
		{Label: "Created", Value: FormatDay(v.CreatedAt, time.Now()), Title: FormatDate(v.CreatedAt)},
	}
}

// exactCount is the full number behind a shortened one, "" when
// FormatCount shows it in full already.
func exactCount(n int64) string {
	if n < 1000 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// Open reports whether the version starts unfolded on the entry page: the
// current one does when its files are not behind the large button.
func (v EntryVersion) Open() bool { return v.Current && len(v.Files) > 1 }

// ButtonNote describes the file under the large download button.
func (f EntryFile) ButtonNote() string { return f.Name + " · " + FormatBytes(f.Size) }
