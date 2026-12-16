package entries

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/store"
)

// versionsOf describes the versions of an entry, newest first:
// "v2[a.txt,readme.txt] v1[a.txt]".
func versionsOf(e Entry) string {
	parts := make([]string, 0, len(e.Versions))
	for _, version := range e.Versions {
		names := make([]string, 0, len(version.Files))
		for _, file := range version.Files {
			names = append(names, file.Name)
		}
		parts = append(parts, version.Label+"["+strings.Join(names, ",")+"]")
	}
	return strings.Join(parts, " ")
}

// fileID finds a file of a version by name.
func fileID(t *testing.T, v Version, name string) int64 {
	t.Helper()
	for _, file := range v.Files {
		if file.Name == name {
			return file.ID
		}
	}
	t.Fatalf("version %s has no file %q", v.Label, name)
	return 0
}

// withFiles creates an entry of ulli whose first version holds the files.
func (u *uploader) withFiles(category int64, title string, files map[string]string, order ...string) int64 {
	u.f.t.Helper()
	in := input(category, title)
	for _, name := range order {
		in.Uploads = append(in.Uploads, u.staged(u.f.ulli, name, files[name]))
	}
	return u.f.create(u.f.ulli, in)
}

func TestTheFirstFileMakesTheFirstVersion(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	// No files, nothing said about a version: there is none.
	plain := f.create(f.ulli, input(games, "Only words"))
	if got := f.get(f.ulli, plain); len(got.Versions) != 0 || len(got.Files) != 0 {
		t.Errorf("entry without files has versions: %s", versionsOf(got))
	}
	if !f.get(f.ulli, plain).KeepVersions {
		t.Error("a new entry does not keep its older versions")
	}

	// A file without a version name: the version is numbered.
	in := input(games, "Farm")
	in.Uploads = []string{up.staged(f.ulli, "farm.txt", "one")}
	numbered := f.create(f.ulli, in)
	if got := versionsOf(f.get(f.ulli, numbered)); got != "v1[farm.txt]" {
		t.Errorf("versions = %q", got)
	}

	// Name and changelog as entered, cleaned up.
	in = input(games, "Bus")
	in.Uploads = []string{up.staged(f.ulli, "bus.txt", "two")}
	in.VersionLabel, in.Changelog = "  v2.3 \t beta ", "Faster belts.\r\n\r\nFixed the corner.\x00  "
	named := f.get(f.ulli, f.create(f.ulli, in))
	if got := versionsOf(named); got != "v2.3 beta[bus.txt]" {
		t.Errorf("versions = %q", got)
	}
	if got := named.Versions[0].Changelog; got != "Faster belts.\n\nFixed the corner." {
		t.Errorf("changelog = %q", got)
	}
	if named.Versions[0].CreatedAt != f.clock.Unix() || fileNames(named) != "bus.txt" {
		t.Errorf("version = %+v, files of the entry = %s", named.Versions[0].EntryVersion, fileNames(named))
	}

	// A named version may wait for its files.
	in = input(games, "Soon")
	in.VersionLabel = "v0.1"
	if got := versionsOf(f.get(f.ulli, f.create(f.ulli, in))); got != "v0.1[]" {
		t.Errorf("versions = %q", got)
	}
}

func TestVersionTextIsLimited(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	in := input(games, "Too much")
	in.VersionLabel = strings.Repeat("v", VersionLabelMaxLen+1)
	in.Changelog = strings.Repeat("ä", ChangelogMaxLen+1)
	_, err := f.svc.Create(ctx, f.ulli, in)
	got := problems(t, err)
	if got["version"] != "Use at most 32 characters." || got["changelog"] != "Use at most 5000 characters." {
		t.Errorf("problems = %v", got)
	}

	// Exactly at the limit is fine, also for letters of several bytes.
	in.VersionLabel = strings.Repeat("ü", VersionLabelMaxLen)
	in.Changelog = strings.Repeat("ä", ChangelogMaxLen)
	id := f.create(f.ulli, in)

	add := VersionInput{Label: strings.Repeat("x", VersionLabelMaxLen+1), Changelog: strings.Repeat("y", ChangelogMaxLen+1),
		Uploads: []string{up.staged(f.ulli, "a.txt", "a")}}
	got = problems(t, f.svc.AddVersion(ctx, f.ulli, id, add))
	if got["version"] != "Use at most 32 characters." || got["changelog"] != "Use at most 5000 characters." {
		t.Errorf("problems of the new version = %v", got)
	}
}

func TestTheEntryFormChangesTheCurrentVersion(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one", "readme.txt": "read"}, "farm.txt", "readme.txt")
	if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm.txt", "two")}}); err != nil {
		t.Fatal(err)
	}
	before := f.get(f.ulli, id)
	if got := versionsOf(before); got != "v2[farm.txt] v1[farm.txt,readme.txt]" {
		t.Fatalf("versions = %q", got)
	}

	// Name, changelog and files of the form are those of the current version.
	change := input(games, "Farm")
	change.VersionLabel, change.Changelog = "v2.0", "Twice the output."
	change.Uploads = []string{up.staged(f.ulli, "notes.txt", "n")}
	// A file of the older version cannot be removed through the form.
	change.RemoveFiles = []int64{fileID(t, before.Versions[0], "farm.txt"), fileID(t, before.Versions[1], "readme.txt")}
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	after := f.get(f.ulli, id)
	if got := versionsOf(after); got != "v2.0[notes.txt] v1[farm.txt,readme.txt]" {
		t.Errorf("versions = %q", got)
	}
	if after.Versions[0].Changelog != "Twice the output." || after.Versions[0].ID != before.Versions[0].ID {
		t.Errorf("current version = %+v", after.Versions[0].EntryVersion)
	}

	// An empty name keeps the name; an empty changelog clears it.
	if err := f.svc.Update(ctx, f.ulli, id, input(games, "Farm")); err != nil {
		t.Fatal(err)
	}
	after = f.get(f.ulli, id)
	if after.Versions[0].Label != "v2.0" || after.Versions[0].Changelog != "" {
		t.Errorf("current version = %+v", after.Versions[0].EntryVersion)
	}

	// The current version may lose all its files and stays the current one.
	change = input(games, "Farm")
	change.RemoveFiles = []int64{fileID(t, after.Versions[0], "notes.txt")}
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	if got := f.get(f.ulli, id); versionsOf(got) != "v2.0[] v1[farm.txt,readme.txt]" || len(got.Files) != 0 {
		t.Errorf("versions = %q, files = %s", versionsOf(got), fileNames(got))
	}
}

func TestVersionNamesAreUniqueWithinAnEntry(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"a.txt": "1"}, "a.txt")
	other := up.withFiles(games, "Bus", map[string]string{"b.txt": "2"}, "b.txt") // has its own "v1"

	const taken = "This entry already has a version named V1. Choose another name."
	add := VersionInput{Label: "V1", Uploads: []string{up.staged(f.ulli, "a.txt", "3")}}
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, add))["version"]; got != taken {
		t.Errorf("message = %q", got)
	}
	if f.uploadCount() != 1 {
		t.Error("the rejected form lost its upload")
	}
	add.Label = "v2"
	if err := f.svc.AddVersion(ctx, f.ulli, id, add); err != nil {
		t.Fatal(err)
	}

	// Renaming the current version to the name of an older one.
	change := input(games, "Farm")
	change.VersionLabel = "V1"
	if got := problems(t, f.svc.Update(ctx, f.ulli, id, change))["version"]; got != taken {
		t.Errorf("message = %q", got)
	}
	// Its own name in other letters is not a clash.
	change.VersionLabel = "V2"
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "V2[a.txt] v1[a.txt]" {
		t.Errorf("versions = %q", got)
	}
	if got := versionsOf(f.get(f.ulli, other)); got != "v1[b.txt]" {
		t.Errorf("the other entry changed: %q", got)
	}

	// Numbering skips names that are in use.
	change.VersionLabel = "v3"
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "a.txt", "4")}}); err != nil {
		t.Fatal(err)
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "v4[a.txt] v3[a.txt] v1[a.txt]" {
		t.Errorf("versions = %q", got)
	}
}

func TestAutomaticVersionNumbers(t *testing.T) {
	cases := []struct {
		others []string
		want   string
	}{
		{nil, "v1"},
		{[]string{"v1"}, "v2"},
		{[]string{"v2", "v1"}, "v3"},
		// Higher than every numbered version, so "v2" never follows "v2.0".
		{[]string{"v2.0"}, "v3"},
		{[]string{"V7.1.3", "v1"}, "v8"},
		{[]string{"v3", "v1"}, "v4"},
		// Names that are not numbers of this kind only count as versions.
		{[]string{"final", "beta"}, "v3"},
		{[]string{"2026-12", "release 9"}, "v3"},
		// A name in use is skipped, whatever its case.
		{[]string{"V3", "first", "second"}, "v4"},
		// Absurd numbers are not continued.
		{[]string{"v99999999999999999999"}, "v2"},
	}
	for _, c := range cases {
		if got := nextLabel(c.others); got != c.want {
			t.Errorf("nextLabel(%q) = %q, want %q", c.others, got, c.want)
		}
	}
}

func TestAddVersion(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one", "readme.txt": "read", "old.txt": "old", "notes.txt": "notes"},
		"farm.txt", "readme.txt", "old.txt", "notes.txt")
	first := f.get(f.ulli, id)
	created := first.UpdatedAt

	f.clock = f.clock.Add(48 * time.Hour)
	add := VersionInput{
		Label: "v2", Changelog: "New layout.",
		// The upload replaces farm.txt although that is kept, and Notes.TXT
		// replaces notes.txt (names differing in case collide on many file
		// systems). readme.txt is carried over, old.txt is left behind.
		// Two uploads of one name are both kept.
		Uploads: []string{up.staged(f.ulli, "farm.txt", "two"), up.staged(f.ulli, "Notes.TXT", "new notes"),
			up.staged(f.ulli, "extra.txt", "e1"), up.staged(f.ulli, "extra.txt", "e2")},
		Keep: []int64{fileID(t, first.Versions[0], "farm.txt"), fileID(t, first.Versions[0], "readme.txt"),
			fileID(t, first.Versions[0], "notes.txt")},
	}
	if err := f.svc.AddVersion(ctx, f.ulli, id, add); err != nil {
		t.Fatal(err)
	}
	got := f.get(f.ulli, id)
	// The files keep their order: a replacement stands where the file it
	// replaces stood, new files follow.
	if v := versionsOf(got); v != "v2[farm.txt,readme.txt,Notes.TXT,extra.txt,extra (2).txt] v1[farm.txt,readme.txt,old.txt,notes.txt]" {
		t.Errorf("versions = %q", v)
	}
	if fileNames(got) != "farm.txt,readme.txt,Notes.TXT,extra.txt,extra (2).txt" {
		t.Errorf("files of the entry are not those of the current version: %s", fileNames(got))
	}
	current := got.Versions[0]
	if current.Changelog != "New layout." || current.CreatedAt != f.clock.Unix() {
		t.Errorf("new version = %+v", current.EntryVersion)
	}
	if got.UpdatedAt != f.clock.Unix() || got.UpdatedAt == created {
		t.Errorf("updated_at = %d, want the time of the new version", got.UpdatedAt)
	}
	if f.uploadCount() != 0 {
		t.Errorf("%d uploads left", f.uploadCount())
	}

	// The carried-over file is the same content, counted from zero.
	carried := current.Files[1]
	original := first.Versions[0].Files[1]
	if carried.BlobHash != original.BlobHash || carried.ID == original.ID || carried.Size != original.Size || carried.ContentType != original.ContentType {
		t.Errorf("carried over %+v from %+v", carried, original)
	}
	if up.refs("read") != 2 || up.refs("one") != 1 || up.refs("two") != 1 {
		t.Errorf("refs: readme %d, old farm %d, new farm %d", up.refs("read"), up.refs("one"), up.refs("two"))
	}

	// Files of the older version can still be downloaded, by the same rule.
	old, err := f.svc.File(ctx, f.ulli, id, fileID(t, got.Versions[1], "old.txt"))
	if err != nil || old.Name != "old.txt" {
		t.Errorf("file of the older version: %+v, %v", old, err)
	}
	if _, err := f.svc.File(ctx, f.olga, id, old.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("file of a private entry for someone else: %v", err)
	}
	if err := f.svc.CountDownload(ctx, id, old.ID); err != nil {
		t.Fatal(err)
	}
	if after := f.get(f.ulli, id); after.Downloads != 1 || after.Versions[1].Files[2].Downloads != 1 || after.Versions[0].Files[1].Downloads != 0 {
		t.Errorf("downloads: entry %d, old file %d", after.Downloads, after.Versions[1].Files[2].Downloads)
	}
}

func TestANewVersionNeedsFiles(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one"}, "farm.txt")
	foreign := up.withFiles(games, "Bus", map[string]string{"bus.txt": "bus"}, "bus.txt")
	theirs := f.get(f.ulli, foreign).Files[0].ID

	const none = "Add at least one file to the new version."
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, VersionInput{}))["files"]; got != none {
		t.Errorf("message = %q", got)
	}
	// A file of another entry cannot be carried over.
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Keep: []int64{theirs, 9999}}))["files"]; got != none {
		t.Errorf("message = %q", got)
	}
	// Neither can someone else's upload, or one that has not finished.
	add := VersionInput{Uploads: []string{up.staged(f.olga, "x.txt", "x")}}
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, add))["files"]; got != "An uploaded file is no longer available. Add it again." {
		t.Errorf("message = %q", got)
	}
	add = VersionInput{Uploads: []string{up.unfinished(f.ulli, "half.txt")}}
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, add))["files"]; got != "A file has not finished uploading. Wait for it or remove it." {
		t.Errorf("message = %q", got)
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "v1[farm.txt]" {
		t.Errorf("a rejected version changed the entry: %q", got)
	}

	// Only files of the current version can be carried over, not older ones.
	if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm2.txt", "two")}}); err != nil {
		t.Fatal(err)
	}
	old := fileID(t, f.get(f.ulli, id).Versions[1], "farm.txt")
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Keep: []int64{old}}))["files"]; got != none {
		t.Errorf("message = %q", got)
	}

	// An entry without any version gets its first one this way.
	empty := f.create(f.ulli, input(games, "Empty"))
	if err := f.svc.AddVersion(ctx, f.ulli, empty, VersionInput{Uploads: []string{up.staged(f.ulli, "first.txt", "f")}}); err != nil {
		t.Fatal(err)
	}
	if got := versionsOf(f.get(f.ulli, empty)); got != "v1[first.txt]" {
		t.Errorf("versions = %q", got)
	}
}

func TestFilesOfANewVersionMustFitTheRules(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one"}, "farm.txt")

	big := up.staged(f.ulli, "big.txt", "123456789")
	exe := up.staged(f.ulli, "tool.exe", "x")
	f.rules(games, "5", "txt")
	err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{big, exe}})
	want := "big.txt is larger than the 5 B allowed per file in this category. tool.exe has a file type that is not allowed in this category. Allowed: txt."
	if got := problems(t, err)["files"]; got != want {
		t.Errorf("message = %q", got)
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "v1[farm.txt]" {
		t.Errorf("versions = %q", got)
	}
}

func TestWhoMayChangeVersions(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	in := published(games, "Farm", store.EntryPublic)
	in.Uploads = []string{up.staged(f.ulli, "farm.txt", "one")}
	id := f.create(f.ulli, in)
	hidden := up.withFiles(games, "Private", map[string]string{"p.txt": "p"}, "p.txt")
	version := func(entry int64) int64 { return f.get(f.ulli, entry).Versions[0].ID }

	cases := []struct {
		name    string
		subject authz.Subject
		entry   int64
		want    error
	}{
		{"another member, entry they can see", f.olga, id, ErrForbidden},
		{"a viewer", f.viewer, id, ErrForbidden},
		{"another member, private entry", f.olga, hidden, ErrNotFound},
		{"an entry that does not exist", f.ulli, 9999, ErrNotFound},
	}
	for _, c := range cases {
		// The right is checked before the form: whose upload it is does
		// not matter here (a viewer cannot upload at all).
		upload := up.staged(f.ulli, "new.txt", "new "+c.name)
		if err := f.svc.AddVersion(ctx, c.subject, c.entry, VersionInput{Uploads: []string{upload}}); !errors.Is(err, c.want) {
			t.Errorf("%s adds a version: %v, want %v", c.name, err, c.want)
		}
		if c.entry == 9999 {
			continue
		}
		if err := f.svc.DeleteVersion(ctx, c.subject, c.entry, version(c.entry)); !errors.Is(err, c.want) {
			t.Errorf("%s deletes a version: %v, want %v", c.name, err, c.want)
		}
	}
	if got := versionsOf(f.get(f.ulli, id)) + " " + versionsOf(f.get(f.ulli, hidden)); got != "v1[farm.txt] v1[p.txt]" {
		t.Errorf("versions = %q", got)
	}

	// A moderator may, also on a private entry of someone else.
	if err := f.svc.AddVersion(ctx, f.mona, hidden, VersionInput{Uploads: []string{up.staged(f.mona, "p2.txt", "p2")}}); err != nil {
		t.Errorf("moderator adds a version: %v", err)
	}
	if err := f.svc.DeleteVersion(ctx, f.mona, hidden, version(hidden)); err != nil {
		t.Errorf("moderator deletes a version: %v", err)
	}
	if got := versionsOf(f.get(f.ulli, hidden)); got != "v1[p.txt]" {
		t.Errorf("versions = %q", got)
	}
}

func TestDeleteVersion(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one"}, "farm.txt")
	other := up.withFiles(games, "Bus", map[string]string{"bus.txt": "bus"}, "bus.txt")
	for _, content := range []string{"two", "three"} {
		if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm.txt", content)}}); err != nil {
			t.Fatal(err)
		}
	}
	versions := f.get(f.ulli, id).Versions // v3, v2, v1

	// A version of another entry is not found through this one.
	theirs := f.get(f.ulli, other).Versions[0].ID
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, theirs); !errors.Is(err, ErrNotFound) {
		t.Errorf("version of another entry: %v", err)
	}
	if got := versionsOf(f.get(f.ulli, other)); got != "v1[bus.txt]" {
		t.Errorf("the other entry lost its version: %q", got)
	}

	// An older version goes with its files; the content is released.
	f.clock = f.clock.Add(time.Hour)
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, versions[1].ID); err != nil {
		t.Fatal(err)
	}
	got := f.get(f.ulli, id)
	if versionsOf(got) != "v3[farm.txt] v1[farm.txt]" || up.refs("two") != 0 || got.UpdatedAt != f.clock.Unix() {
		t.Errorf("versions = %q, refs of the deleted file = %d, updated %d", versionsOf(got), up.refs("two"), got.UpdatedAt)
	}
	if _, err := f.svc.File(ctx, f.ulli, id, versions[1].Files[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("file of the deleted version: %v", err)
	}
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, versions[1].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting it twice: %v", err)
	}

	// Without the current version, the one before it is the current one.
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, versions[0].ID); err != nil {
		t.Fatal(err)
	}
	got = f.get(f.ulli, id)
	if versionsOf(got) != "v1[farm.txt]" || fileNames(got) != "farm.txt" || got.Files[0].ID != versions[2].Files[0].ID {
		t.Errorf("versions = %q", versionsOf(got))
	}
	// The last version may go too: the entry stays, without files.
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, versions[2].ID); err != nil {
		t.Fatal(err)
	}
	if got = f.get(f.ulli, id); len(got.Versions) != 0 || len(got.Files) != 0 || up.refs("one") != 0 {
		t.Errorf("versions = %q", versionsOf(got))
	}
}

func TestWithoutHistoryOnlyTheNewestVersionIsKept(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	in := input(games, "Farm")
	in.Uploads = []string{up.staged(f.ulli, "farm.txt", "one"), up.staged(f.ulli, "readme.txt", "read")}
	in.KeepVersions = boolPtr(false)
	id := f.create(f.ulli, in)
	first := f.get(f.ulli, id)
	if first.KeepVersions {
		t.Fatal("the switch was not stored")
	}

	add := VersionInput{
		Uploads: []string{up.staged(f.ulli, "farm.txt", "two")},
		Keep:    []int64{fileID(t, first.Versions[0], "readme.txt")},
	}
	if err := f.svc.AddVersion(ctx, f.ulli, id, add); err != nil {
		t.Fatal(err)
	}
	got := f.get(f.ulli, id)
	if versionsOf(got) != "v2[farm.txt,readme.txt]" {
		t.Errorf("versions = %q", versionsOf(got))
	}
	// What was replaced is released, what was carried over is kept.
	if up.refs("one") != 0 || up.refs("read") != 1 || up.refs("two") != 1 {
		t.Errorf("refs: old farm %d, readme %d, new farm %d", up.refs("one"), up.refs("read"), up.refs("two"))
	}
	// The new version must still be told from the one it replaces.
	add = VersionInput{Label: "v2", Uploads: []string{up.staged(f.ulli, "farm.txt", "three")}}
	if got := problems(t, f.svc.AddVersion(ctx, f.ulli, id, add))["version"]; got != "This entry already has a version named v2. Choose another name." {
		t.Errorf("message = %q", got)
	}

	// An update that says nothing about the switch leaves it alone.
	if err := f.svc.Update(ctx, f.ulli, id, input(games, "Farm")); err != nil {
		t.Fatal(err)
	}
	if f.get(f.ulli, id).KeepVersions {
		t.Error("the switch changed without being asked")
	}
}

func TestTurningTheHistoryOffRemovesOlderVersions(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one"}, "farm.txt")
	for _, content := range []string{"two", "three"} {
		if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm.txt", content)}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "v3[farm.txt] v2[farm.txt] v1[farm.txt]" {
		t.Fatalf("versions = %q", got)
	}

	// A form that is rejected removes nothing.
	change := input(games, "")
	change.KeepVersions = boolPtr(false)
	if got := problems(t, f.svc.Update(ctx, f.ulli, id, change))["title"]; got == "" {
		t.Fatal("the form without a title was accepted")
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "v3[farm.txt] v2[farm.txt] v1[farm.txt]" {
		t.Fatalf("versions after the rejected form = %q", got)
	}

	// Off: only the current version stays; it may take a name that is free now.
	change = input(games, "Farm")
	change.KeepVersions = boolPtr(false)
	change.VersionLabel = "v1"
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	got := f.get(f.ulli, id)
	if versionsOf(got) != "v1[farm.txt]" || got.KeepVersions {
		t.Errorf("versions = %q, keeps older = %v", versionsOf(got), got.KeepVersions)
	}
	if up.refs("one") != 0 || up.refs("two") != 0 || up.refs("three") != 1 {
		t.Errorf("refs: %d %d %d", up.refs("one"), up.refs("two"), up.refs("three"))
	}

	// On again: from now on versions are kept.
	change = input(games, "Farm")
	change.KeepVersions = boolPtr(true)
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm.txt", "four")}}); err != nil {
		t.Fatal(err)
	}
	if got := versionsOf(f.get(f.ulli, id)); got != "v2[farm.txt] v1[farm.txt]" {
		t.Errorf("versions = %q", got)
	}
}

func TestOlderVersionsCountForTheQuota(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	f.quota(store.RoleUploader, 30)
	id := up.withFiles(games, "Farm", map[string]string{"farm.bin": "1234567890", "readme.txt": "12345"}, "farm.bin", "readme.txt")
	used := func() int64 {
		t.Helper()
		st, err := up.svc.Storage(ctx, f.ulli)
		if err != nil {
			t.Fatal(err)
		}
		return st.Used
	}
	if used() != 15 {
		t.Fatalf("used = %d, want 15", used())
	}

	// A new file counts on top of the old one; the readme that is carried
	// over is the same content in the same entry and counts once.
	first := f.get(f.ulli, id)
	add := VersionInput{
		Uploads: []string{up.staged(f.ulli, "farm.bin", "abcdefghij")},
		Keep:    []int64{fileID(t, first.Versions[0], "readme.txt")},
	}
	if err := f.svc.AddVersion(ctx, f.ulli, id, add); err != nil {
		t.Fatal(err)
	}
	if used() != 25 {
		t.Errorf("used with two versions = %d, want 25", used())
	}
	// 5 bytes are left: a third version of 10 bytes does not fit.
	if _, err := up.svc.Create(ctx, f.ulli, "farm.bin", 10); err == nil {
		t.Error("an upload beyond the quota was accepted")
	}

	// Deleting the older version frees its room, but not the readme's.
	if err := f.svc.DeleteVersion(ctx, f.ulli, id, first.Versions[0].ID); err != nil {
		t.Fatal(err)
	}
	if used() != 15 {
		t.Errorf("used after deleting the older version = %d, want 15", used())
	}
}

func TestMovingAnEntryChecksOlderVersionsToo(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	strict := f.category(0, "Texts", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.bin": "one"}, "farm.bin")
	if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm.txt", "two")}}); err != nil {
		t.Fatal(err)
	}
	f.rules(strict, "", "txt")

	move := input(strict, "Farm")
	err := f.svc.Update(ctx, f.ulli, id, move)
	if got := problems(t, err)["files"]; got != "farm.bin has a file type that is not allowed in this category. Allowed: txt." {
		t.Errorf("message = %q", got)
	}
	// Without its older versions the entry fits.
	move.KeepVersions = boolPtr(false)
	if err := f.svc.Update(ctx, f.ulli, id, move); err != nil {
		t.Fatalf("move without the older version: %v", err)
	}
	if got := f.get(f.ulli, id); got.CategoryID != strict || versionsOf(got) != "v2[farm.txt]" {
		t.Errorf("category %d, versions %q", got.CategoryID, versionsOf(got))
	}
}

func TestDeletingAnEntryRemovesItsVersions(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	id := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one"}, "farm.txt")
	if err := f.svc.AddVersion(ctx, f.ulli, id, VersionInput{Uploads: []string{up.staged(f.ulli, "farm.txt", "two")}}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, f.ulli, id); err != nil {
		t.Fatal(err)
	}
	var versions, files int
	if err := f.db.QueryRow(`SELECT (SELECT COUNT(*) FROM entry_versions), (SELECT COUNT(*) FROM entry_files)`).Scan(&versions, &files); err != nil {
		t.Fatal(err)
	}
	if versions != 0 || files != 0 || up.refs("one") != 0 || up.refs("two") != 0 {
		t.Errorf("left behind: %d versions, %d files, refs %d and %d", versions, files, up.refs("one"), up.refs("two"))
	}
}

// The database itself refuses a file whose version belongs to another
// entry: a download checks the rights of the entry the file names.
func TestAFileCannotJoinAVersionOfAnotherEntry(t *testing.T) {
	f := newFixture(t)
	up := newUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	mine := up.withFiles(games, "Farm", map[string]string{"farm.txt": "one"}, "farm.txt")
	other := up.withFiles(games, "Bus", map[string]string{"bus.txt": "bus"}, "bus.txt")
	file := f.get(f.ulli, mine).Files[0]
	theirs := f.get(f.ulli, other).Versions[0].ID

	_, err := f.db.Exec(`INSERT INTO entry_files (entry_id, version_id, blob_hash, name, size, content_type, position, created_at)
		VALUES (?, ?, ?, 'smuggled.txt', 3, 'text/plain', 9, 1)`, mine, theirs, file.BlobHash)
	if err == nil || !strings.Contains(err.Error(), "a file must belong to a version of its own entry") {
		t.Errorf("error = %v", err)
	}
}
