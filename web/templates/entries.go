package templates

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/xypep/flowshelf/internal/images"
)

// EntryURL is the address of an entry page.
func EntryURL(id int64) string { return "/e/" + strconv.FormatInt(id, 10) }

// EntryEditURL is the address of an entry's edit form.
func EntryEditURL(id int64) string { return EntryURL(id) + "/edit" }

// Addresses of the entry pages that do not belong to one entry.
const (
	NewEntryPath    = "/entries/new"
	EntriesPath     = "/entries"
	EntryFieldsPath = "/entries/fields"
	// EntryTagsPath answers the tag field of the form: what was typed
	// comes back as chips.
	EntryTagsPath = "/entries/tags"
	LibraryPath   = "/library"
)

// NewEntryURL opens the entry form with a category already chosen.
func NewEntryURL(categoryID int64) string {
	if categoryID == 0 {
		return NewEntryPath
	}
	return NewEntryPath + "?category=" + strconv.FormatInt(categoryID, 10)
}

// EntryFieldOption is one choice of a select or multiselect field.
type EntryFieldOption struct {
	Value    string
	Label    string
	Selected bool
}

// EntryAxis is one of the three inputs of a dimensions field.
type EntryAxis struct {
	Name  string
	Label string
	Value string
}

// Short is the hint inside the input: the three inputs share one row and
// are too narrow for the whole word, which the accessible name carries.
func (a EntryAxis) Short() string {
	if a.Label == "" {
		return ""
	}
	return a.Label[:1]
}

// EntryFieldInput is one of the category's fields in the entry form.
type EntryFieldInput struct {
	Name     string // control name
	Label    string
	Kind     string // text, number, select, multiselect, bool or dimensions
	Unit     string
	Required bool
	Value    string // text and number; "yes", "no" or "" for bool
	Options  []EntryFieldOption
	Axes     [3]EntryAxis
	Error    string
}

// ID is the element id of the (first) control.
func (f EntryFieldInput) ID() string { return "f-" + f.Name }

// Caption is the label with the unit, if there is one.
func (f EntryFieldInput) Caption() string {
	if f.Unit == "" {
		return f.Label
	}
	return f.Label + " (" + f.Unit + ")"
}

// EntryForm carries the state of the entry form.
type EntryForm struct {
	ID         int64 // 0 for a new entry
	Categories []CategoryOption
	CategoryID int64

	Title          string
	Description    string
	Visibility     string
	OriginalAuthor string
	SourceURL      string
	License        string
	Videos         string
	Tags           TagsFieldData
	// NotSaved is set when saving was tried and failed; Errors alone can
	// also hold what a refreshed form has to say about its tags.
	NotSaved bool

	AnonymousDownload bool
	// OffersAnonymousDownload is true on instances that are open to
	// visitors without an account; only there the switch means something.
	OffersAnonymousDownload bool

	// FieldsLegend names the group of category fields ("Minecraft fields").
	FieldsLegend string
	Fields       []EntryFieldInput

	// Files are the files the entry already has, Uploads finished uploads
	// that become files when the form is saved.
	Files   []EntryFormFile
	Uploads []EntryFormUpload
	// Upload are the rules for files in the chosen category.
	Upload UploadHintData
	// VersionLabel and Changelog describe the current version, the one
	// the files of the form belong to. CurrentVersion is the name it is
	// stored under; "" when the entry has no version yet.
	VersionLabel   string
	Changelog      string
	CurrentVersion string
	// KeepVersions is the state of the "Keep older versions" switch.
	KeepVersions bool
	// Versions are the versions of the entry, newest first.
	Versions []EntryVersion
	// Images are the pictures the entry already shows, ImageUploads
	// finished picture uploads that are added when the form is saved.
	Images       []EntryFormImage
	ImageUploads []EntryFormUpload
	// ImageRules are the rules for one picture.
	ImageRules UploadHintData
	// Storage says how much of their quota the member uses; empty when
	// their role has no quota.
	Storage string
	// Texts is the text contents part.
	Texts EntryTextsForm

	// Published says how the entry is stored right now.
	Published bool
	Errors    map[string]string

	// Smart is the pasted text of the smart import tab; nil elsewhere.
	Smart *SmartPanel
}

// Method names the tab of the new-entry page the form is shown on.
func (f EntryForm) Method() string {
	if f.Smart != nil {
		return "smart"
	}
	return "upload"
}

// SmartTargets are the fields of the form a selection of pasted text can
// be sent to, by the element id of their control.
func SmartTargets(fields []EntryFieldInput) []SmartTarget {
	targets := []SmartTarget{
		{ID: "f-title", Label: "Title"}, {ID: "f-description", Label: "Description"}, {ID: "f-tags", Label: "Tags"},
		{ID: "f-original_author", Label: "Original author"}, {ID: "f-source_url", Label: "Source"}, {ID: "f-license", Label: "License"},
	}
	for _, f := range fields {
		// Several boxes or three inputs take no single selection.
		if f.Kind != "multiselect" && f.Kind != "dimensions" {
			targets = append(targets, SmartTarget{ID: f.ID(), Label: f.Label})
		}
	}
	return targets
}

// EntryFormFile is a file of the entry in the edit form.
type EntryFormFile struct {
	ID   int64
	Name string
	Size int64
	// Remove is the state of its "Remove" checkbox.
	Remove bool
}

// EntryFormImage is a picture of the entry in the edit form.
type EntryFormImage struct {
	ID            int64
	Size          int64
	Width, Height int64
	Thumbnail     Picture
	// Remove is the state of its "Remove" checkbox, Cover that of its
	// "Cover" choice.
	Remove bool
	Cover  bool
}

// Measurements describes the picture: "1920 × 1080 px · 1.2 MB".
func (i EntryFormImage) Measurements() string {
	return fmt.Sprintf("%d × %d px · %s", i.Width, i.Height, FormatBytes(i.Size))
}

// EntryFormUpload is a finished upload waiting in the form.
type EntryFormUpload struct {
	ID   string
	Name string
	Size int64
}

// OlderVersions counts the versions behind the current one.
func (f EntryForm) OlderVersions() int {
	if len(f.Versions) == 0 {
		return 0
	}
	return len(f.Versions) - 1
}

// KeepVersionsHint explains the "Keep older versions" switch, and what
// switching it off would remove.
func (f EntryForm) KeepVersionsHint() string {
	hint := "When you add a new version, the one before it stays available for download."
	switch older := f.OlderVersions(); {
	case older == 1:
		hint += " Switching this off removes the older version and its files when you save."
	case older > 1:
		hint += " Switching this off removes the " + strconv.Itoa(older) + " older versions and their files when you save."
	}
	return hint
}

// EntryVersion is a version of an entry with its files.
type EntryVersion struct {
	ID        int64
	Label     string
	CreatedAt int64
	// ChangelogHTML is sanitised, see package markdown.
	ChangelogHTML string
	Files         []EntryFile
	// Texts are the text contents of the version.
	Texts []EntryTextLink
	// Size is what the files weigh together.
	Size int64
	// Current marks the newest version, the one people download.
	Current bool
}

// Summary describes the version in one line: "Dec 12, 2026 · 2 files · 4.2 KB".
func (v EntryVersion) Summary() string {
	line := FormatDate(v.CreatedAt)
	switch {
	case len(v.Files) > 0:
		line += " · " + plural(len(v.Files), "file", "files") + " · " + FormatBytes(v.Size)
	case len(v.Texts) == 0:
		line += " · No files"
	}
	if len(v.Texts) > 0 {
		line += " · " + plural(len(v.Texts), "text", "texts")
	}
	return line
}

// EntryTextLink is a text of a version in the version list.
type EntryTextLink struct {
	Name string
	Size int64
	URL  string
}

// DeleteNote says what deleting the version removes.
func (v EntryVersion) DeleteNote() string {
	what := v.Label
	switch {
	case len(v.Files) > 0 && len(v.Texts) > 0:
		what += " with its " + plural(len(v.Files), "file", "files") + " and " + plural(len(v.Texts), "text", "texts")
	case len(v.Files) > 0:
		what += " and its " + plural(len(v.Files), "file", "files")
	case len(v.Texts) > 0:
		what += " and its " + plural(len(v.Texts), "text", "texts")
	}
	if v.Current {
		return "Deletes " + what + " for good. The version before it becomes the current one."
	}
	return "Deletes " + what + " for good."
}

// NewVersionURL is the form for a new version of an entry.
func NewVersionURL(entryID int64) string { return EntryURL(entryID) + "/versions/new" }

// VersionsURL is where a new version is sent.
func VersionsURL(entryID int64) string { return EntryURL(entryID) + "/versions" }

// DeleteVersionURL is where the deletion of a version is sent.
func DeleteVersionURL(entryID, versionID int64) string {
	return fmt.Sprintf("%s/versions/%d/delete", EntryURL(entryID), versionID)
}

// VersionFormFile is a file of the current version in the form for a new
// version.
type VersionFormFile struct {
	ID   int64
	Name string
	Size int64
	// Keep is the state of its "Keep" checkbox.
	Keep bool
}

// VersionForm is the form for a new version of an entry.
type VersionForm struct {
	EntryID    int64
	EntryTitle string
	// CategoryID is the category of the entry: its rules apply to the files.
	CategoryID int64
	// Current is the name of the version the new one replaces; "" when
	// the entry has none.
	Current string
	// KeepVersions says whether the replaced version stays available.
	KeepVersions bool

	Label     string
	Changelog string
	// Files are the files of the current version, Uploads finished
	// uploads that become files of the new one.
	Files   []VersionFormFile
	Uploads []EntryFormUpload
	Upload  UploadHintData
	// Texts are the text contents part: the texts of the current version
	// (Remove means "not kept" here) and the one being added.
	Texts EntryTextsForm
	// Storage says how much of their quota the member uses; empty when
	// their role has no quota.
	Storage string
	Errors  map[string]string
}

// Fate says what happens to the version that is replaced.
func (f VersionForm) Fate() string {
	switch {
	case f.Current == "":
		return ""
	case f.KeepVersions:
		return f.Current + " stays available as an older version."
	}
	return "This entry keeps only its newest version: " + f.Current + " and the files you do not keep are removed."
}

// EntryFile is a file on the entry page.
type EntryFile struct {
	Name      string
	Size      int64
	Downloads int64
	// URL is where the file is downloaded.
	URL string
}

// Note describes the file below its name: "4.2 MB · 12 downloads".
func (f EntryFile) Note() string {
	note := FormatBytes(f.Size)
	if f.Downloads > 0 {
		note += " · " + plural(int(f.Downloads), "download", "downloads")
	}
	return note
}

// EntryFileRoute is the route of file downloads.
const EntryFileRoute = "/e/{id}/files/{file}/{name}"

// EntryFileURL is the address a file of an entry is downloaded from. The
// name is part of it, so tools like wget save the file under its name.
func EntryFileURL(entryID, fileID int64, name string) string {
	return fmt.Sprintf("%s/files/%d/%s", EntryURL(entryID), fileID, url.PathEscape(name))
}

// LoginURL is the sign-in page that returns to the given address.
func LoginURL(next string) string {
	return "/login?next=" + url.QueryEscape(next)
}

// Action is where the form is sent.
func (f EntryForm) Action() templ.SafeURL {
	if f.ID == 0 {
		return templ.SafeURL(EntriesPath)
	}
	return templ.SafeURL(EntryURL(f.ID))
}

// Licenses are offered as suggestions; any text is accepted.
var Licenses = []string{
	"All rights reserved", "CC0 1.0", "CC BY 4.0", "CC BY-SA 4.0", "CC BY-NC 4.0", "CC BY-NC-SA 4.0",
	"MIT", "Apache-2.0", "GPL-3.0", "Public domain",
}

// visibilityChoices are the options of the visibility control, most
// careful first.
var visibilityChoices = []struct{ Value, Label, Hint string }{
	{"private", "Private", "Only you and the moderators can see it."},
	{"unlisted", "Unlisted", "Anyone with the link can open it. It does not show up in lists or search."},
	{"public", "Public", "Listed for everyone who can open the category."},
}

// EntryBadges are the state markers of an entry. The normal case, a
// published public entry, has none.
type EntryBadges struct {
	Draft      bool
	Visibility string // public, unlisted or private
	// Verified and Pinned are set where the list of badges shows the
	// marks itself. Cards show them from their own fields.
	Verified bool
	Pinned   bool
	// Hidden marks an entry a moderator has taken out of sight. Only its
	// owner and moderators ever get to see the badge.
	Hidden bool
}

// Any reports whether there is anything to show.
func (b EntryBadges) Any() bool {
	return b.Hidden || b.Pinned || b.Verified || b.Draft || b.Visibility != "public"
}

// Marked reports whether a card has a state to show. Unlike Any, the zero
// value counts as nothing: cards of public listings do not set badges.
func (b EntryBadges) Marked() bool {
	return b.Hidden || b.Draft || b.Visibility == "private" || b.Visibility == "unlisted"
}

// EntryRow is one entry in a list.
type EntryRow struct {
	ID      int64
	Title   string
	Excerpt string
	// Snippet replaces the excerpt in search results: the part of the
	// description around the hits.
	Snippet   []Mark
	Category  string // full category name path
	OwnerName string
	UpdatedAt int64
	Badges    EntryBadges
	CanEdit   bool
}

// Mark is a piece of text; Hit pieces are highlighted as search hits.
type Mark struct {
	Text string
	Hit  bool
}

// UploadsPath is where resumable uploads are created; one upload lives
// below it.
const UploadsPath = "/uploads"

// UploadURL is the address of one upload.
func UploadURL(id string) string { return UploadsPath + "/" + id }

// SearchPath is the address of the global search.
const SearchPath = "/search"

// SearchURL is the address of the results for a query.
func SearchURL(query string) string { return SearchView{Query: query}.URL() }

// SearchVerifiedParam narrows a search to verified entries.
const SearchVerifiedParam = "verified"

// SearchView is the search page: the query and, once searched, its hits.
type SearchView struct {
	Query string
	// Verified keeps only the entries a moderator has confirmed.
	Verified bool
	Searched bool
	Rows     []EntryRow
	Pager    Pager
}

// URL is the address of this search, without a page.
func (v SearchView) URL() string {
	query := url.Values{}
	if v.Query != "" {
		query.Set("q", v.Query)
	}
	if v.Verified {
		query.Set(SearchVerifiedParam, "1")
	}
	if len(query) == 0 {
		return SearchPath
	}
	return SearchPath + "?" + query.Encode()
}

// Heading words the number of hits ("1 verified entry for “iron”").
func (v SearchView) Heading() string {
	count := strconv.Itoa(v.Pager.Total) + v.kind(" entries")
	if v.Pager.Total == 1 {
		count = "1" + v.kind(" entry")
	}
	return count + " for “" + v.Query + "”"
}

func (v SearchView) kind(noun string) string {
	if v.Verified {
		return " verified" + noun
	}
	return noun
}

// EmptyHeading is the headline when nothing was found.
func (v SearchView) EmptyHeading() string {
	return "No" + v.kind(" entries") + " match “" + v.Query + "”"
}

// EmptyHint says what to try when nothing was found.
func (v SearchView) EmptyHint() string {
	if v.Verified {
		return "Only verified entries were searched. Entries you are not allowed to see are never found."
	}
	return "Check the spelling or try fewer words. Entries you are not allowed to see are never found."
}

// Pager describes the pages of a list.
type Pager struct {
	Page  int
	Pages int
	Total int
	// BaseURL is the list address without the page parameter; it may
	// already contain a query string.
	BaseURL string
}

// URL returns the address of a page.
func (p Pager) URL(page int) templ.SafeURL {
	if page <= 1 {
		return templ.SafeURL(p.BaseURL)
	}
	sep := "?"
	for _, c := range p.BaseURL {
		if c == '?' {
			sep = "&"
			break
		}
	}
	return templ.SafeURL(p.BaseURL + sep + "page=" + strconv.Itoa(page))
}

// updatedLabel is the "Updated 3 days ago" line.
func updatedLabel(unix int64) string {
	return "Updated " + RelativeTime(unix, time.Now())
}

func initialOf(name string) string {
	return Viewer{Username: name}.Initial()
}

// UploadHintData is what the dropzone says about the rules of the chosen
// category (or of the instance while no category is chosen).
type UploadHintData struct {
	MaxBytes int64
	// Types are the allowed file endings ("zip, png"); empty = every type.
	Types string
}

// ---- Pictures ---------------------------------------------------------------

// EntryImageURL is the address of one preview of a picture of an entry.
func EntryImageURL(entryID, imageID int64, variant images.Variant, format images.Format) string {
	return fmt.Sprintf("%s/images/%d/%s.%s", EntryURL(entryID), imageID, variant.Name, format)
}

// Picture is a picture of an entry, ready for a <picture> element in the
// 16:10 box of cards and grids. Browsers pick AVIF when they can and the
// size that fits the screen.
type Picture struct {
	// AVIF and WebP are the srcset values of the card sizes.
	AVIF, WebP string
	// Src is the picture for browsers that do not choose themselves.
	Src string
	// Thumb is the smallest cut, for thumbnails that are never wide.
	Thumb string
	// Full is the large, uncut picture.
	Full string
	// Whole pictures (square, portrait) are shown inside the box with
	// space at the sides instead of filling it.
	Whole bool
}

// PictureOf describes the picture imageID of an entry; width and height are
// the measurements of the original.
func PictureOf(entryID, imageID int64, width, height int) Picture {
	info := images.Info{Width: width, Height: height}
	p := Picture{
		Src:   EntryImageURL(entryID, imageID, images.Card640, images.WebP),
		Thumb: EntryImageURL(entryID, imageID, images.Card320, images.WebP),
		Full:  EntryImageURL(entryID, imageID, images.Full1920, images.WebP),
		Whole: images.Whole(width, height),
	}
	p.AVIF = cardSet(entryID, imageID, info, images.AVIF)
	p.WebP = cardSet(entryID, imageID, info, images.WebP)
	return p
}

// cardSet lists the card sizes of a picture as a srcset. Each is described
// by the width of the 16:10 box it fills, which is what the sizes attribute
// talks about: for a picture that is shown whole (and so is narrower than
// its box) that is more than its own width. A small picture is not
// enlarged, so its larger sizes are all the same: they are left out.
func cardSet(entryID, imageID int64, info images.Info, format images.Format) string {
	var set []string
	last := 0
	for _, variant := range images.CardVariants {
		fills, h := variant.Size(info)
		if images.Whole(info.Width, info.Height) {
			fills = h * variant.Width / variant.Height
		}
		if fills <= last {
			break
		}
		last = fills
		set = append(set, fmt.Sprintf("%s %dw", EntryImageURL(entryID, imageID, variant, format), fills))
	}
	return strings.Join(set, ", ")
}
