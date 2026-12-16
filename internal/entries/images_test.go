package entries

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/store"
)

// fakeConverter stands in for libvips: every file is a picture whose
// measurements are written in its content ("picture 800x500 …"). The real
// check is tested in internal/images and internal/uploads.
type fakeConverter struct{}

func (fakeConverter) Available() error { return nil }

func (fakeConverter) Probe(_ context.Context, path string) (images.Info, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return images.Info{}, err
	}
	var info images.Info
	if _, err := fmt.Sscanf(string(data), "picture %dx%d", &info.Width, &info.Height); err != nil {
		return images.Info{}, images.ErrNotAnImage
	}
	return info, nil
}

// picture uploads a picture of the given measurements completely and
// returns the upload ID. note makes the content (and its size) differ.
func (u *uploader) picture(subject authz.Subject, width, height int, note string) string {
	u.f.t.Helper()
	content := pictureContent(width, height, note)
	up, err := u.svc.CreatePicture(ctx, subject, note+".png", int64(len(content)))
	if err != nil {
		u.f.t.Fatalf("create picture upload: %v", err)
	}
	if up, err = u.svc.Append(ctx, subject, up.ID, 0, strings.NewReader(content)); err != nil || !up.Complete {
		u.f.t.Fatalf("upload picture %q: %+v (%v)", note, up, err)
	}
	return up.ID
}

func pictureContent(width, height int, note string) string {
	return fmt.Sprintf("picture %dx%d %s", width, height, note)
}

func newPictureUploader(f *fixture) *uploader {
	u := newUploader(f)
	u.svc.AcceptPictures(fakeConverter{})
	return u
}

// shapes lists the pictures of an entry as "800x500,640x640".
func shapes(e Entry) string {
	list := make([]string, 0, len(e.Images))
	for _, image := range e.Images {
		list = append(list, fmt.Sprintf("%dx%d", image.Width, image.Height))
	}
	return strings.Join(list, ",")
}

func TestPicturesAreAttachedFromPictureUploads(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	in := input(games, "With pictures")
	in.Images = []string{up.picture(f.ulli, 800, 500, "first"), up.picture(f.ulli, 640, 640, "second")}
	id := f.create(f.ulli, in)

	entry := f.get(f.ulli, id)
	if shapes(entry) != "800x500,640x640" {
		t.Fatalf("pictures = %q", shapes(entry))
	}
	cover := entry.Images[0]
	if cover.Size != int64(len(pictureContent(800, 500, "first"))) || len(cover.BlobHash) != 64 || cover.EntryID != id {
		t.Errorf("first picture = %+v", cover)
	}
	// The uploads are used up; the content is held by the pictures alone.
	if n := f.uploadCount(); n != 0 {
		t.Errorf("uploads left after attaching: %d", n)
	}
	if refs := up.refs(pictureContent(800, 500, "first")); refs != 1 {
		t.Errorf("content refs = %d, want 1", refs)
	}
	if len(entry.Files) != 0 {
		t.Errorf("pictures became files: %+v", entry.Files)
	}

	// Editing: one more picture, the first removed. The same ID twice counts once.
	more := up.picture(f.ulli, 1200, 800, "third")
	change := input(games, "With pictures")
	change.Images = []string{more, more, ""}
	change.RemoveImages = []int64{cover.ID}
	if err := f.svc.Update(ctx, f.ulli, id, change); err != nil {
		t.Fatal(err)
	}
	if got := shapes(f.get(f.ulli, id)); got != "640x640,1200x800" {
		t.Errorf("pictures after the change = %q", got)
	}
	if refs := up.refs(pictureContent(800, 500, "first")); refs != 0 {
		t.Errorf("removed picture still holds its content: refs = %d", refs)
	}
	// Saving again without naming pictures changes nothing.
	if err := f.svc.Update(ctx, f.ulli, id, input(games, "With pictures")); err != nil {
		t.Fatal(err)
	}
	if got := shapes(f.get(f.ulli, id)); got != "640x640,1200x800" {
		t.Errorf("pictures after an unrelated save = %q", got)
	}
}

func TestTheCoverIsTheFirstPicture(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	in := input(games, "Album")
	in.Images = []string{up.picture(f.ulli, 100, 100, "a"), up.picture(f.ulli, 200, 200, "b"), up.picture(f.ulli, 300, 300, "c")}
	id := f.create(f.ulli, in)
	other := input(games, "Other album")
	other.Images = []string{up.picture(f.ulli, 900, 900, "z")}
	foreign := f.get(f.ulli, f.create(f.ulli, other)).Images[0]

	pictures := f.get(f.ulli, id).Images
	save := func(change func(*Input)) string {
		t.Helper()
		edit := input(games, "Album")
		change(&edit)
		if err := f.svc.Update(ctx, f.ulli, id, edit); err != nil {
			t.Fatal(err)
		}
		return shapes(f.get(f.ulli, id))
	}

	if got := save(func(in *Input) { in.Cover = pictures[2].ID }); got != "300x300,100x100,200x200" {
		t.Errorf("after choosing the third as cover: %q", got)
	}
	// Choosing the cover again, a picture of another entry or nothing keeps the order.
	if got := save(func(in *Input) { in.Cover = pictures[2].ID }); got != "300x300,100x100,200x200" {
		t.Errorf("after choosing the cover again: %q", got)
	}
	if got := save(func(in *Input) { in.Cover = foreign.ID }); got != "300x300,100x100,200x200" {
		t.Errorf("after naming a picture of another entry: %q", got)
	}
	if got := save(func(in *Input) { in.Cover = 987654 }); got != "300x300,100x100,200x200" {
		t.Errorf("after naming an unknown picture: %q", got)
	}
	// A picture that is removed in the same form cannot become the cover.
	got := save(func(in *Input) { in.Cover = pictures[1].ID; in.RemoveImages = []int64{pictures[1].ID} })
	if got != "300x300,100x100" {
		t.Errorf("after removing the chosen cover: %q", got)
	}
	// Removing the cover makes the next picture the cover; new ones go to the end.
	got = save(func(in *Input) {
		in.RemoveImages = []int64{pictures[2].ID}
		in.Images = []string{up.picture(f.ulli, 400, 400, "d")}
	})
	if got != "100x100,400x400" {
		t.Errorf("after removing the cover and adding a picture: %q", got)
	}
	if got := shapes(f.get(f.ulli, foreign.EntryID)); got != "900x900" {
		t.Errorf("the other entry changed: %q", got)
	}
}

func TestOnlyOwnFinishedPictureUploadsCanBeAttached(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	unfinished, err := up.svc.CreatePicture(ctx, f.ulli, "slow.png", 100)
	if err != nil {
		t.Fatal(err)
	}
	const gone = "An uploaded picture is no longer available. Add it again."
	cases := []struct {
		name, id, want string
	}{
		{"someone else's picture", up.picture(f.olga, 10, 10, "olga"), gone},
		{"unknown upload", strings.Repeat("ab", 16), gone},
		{"not an upload ID", "../../etc/passwd", gone},
		{"unfinished", unfinished.ID, "A picture has not finished uploading. Wait for it or remove it."},
		// A file upload was never checked to be a picture.
		{"a file upload", up.staged(f.ulli, "really.png", pictureContent(10, 10, "file")), gone},
	}
	for _, tc := range cases {
		in := input(games, "Entry")
		in.Images = []string{tc.id}
		_, err := f.svc.Create(ctx, f.ulli, in)
		if got := problems(t, err)["images"]; got != tc.want {
			t.Errorf("%s: message = %q, want %q", tc.name, got, tc.want)
		}
	}

	// And the other way round: a picture upload is not a file.
	in := input(games, "Entry")
	in.Uploads = []string{up.picture(f.ulli, 10, 10, "mine")}
	_, err = f.svc.Create(ctx, f.ulli, in)
	if got := problems(t, err)["files"]; got != "An uploaded file is no longer available. Add it again." {
		t.Errorf("picture upload as a file: message = %q", got)
	}
	var entries int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&entries); err != nil || entries != 0 {
		t.Errorf("%d entries were created (%v)", entries, err)
	}
}

func TestPicturesOfOtherEntriesCannotBeRemoved(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	mine := input(games, "Mine")
	mine.Images = []string{up.picture(f.ulli, 10, 10, "mine")}
	mineID := f.create(f.ulli, mine)
	theirs := input(games, "Theirs")
	theirs.Images = []string{up.picture(f.olga, 20, 20, "theirs")}
	theirsID := f.create(f.olga, theirs)
	target := f.get(f.olga, theirsID).Images[0]

	edit := input(games, "Mine")
	edit.RemoveImages = []int64{target.ID}
	if err := f.svc.Update(ctx, f.ulli, mineID, edit); err != nil {
		t.Fatal(err)
	}
	if got := shapes(f.get(f.olga, theirsID)); got != "20x20" {
		t.Errorf("someone else's picture was removed: %q", got)
	}
	if got := shapes(f.get(f.ulli, mineID)); got != "10x10" {
		t.Errorf("own pictures = %q", got)
	}
}

func TestPictureCountIsLimited(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	in := input(games, "Many pictures")
	for i := 0; i < MaxImages; i++ {
		in.Images = append(in.Images, up.picture(f.ulli, 10+i, 10, fmt.Sprintf("p%d", i)))
	}
	id := f.create(f.ulli, in)

	edit := input(games, "Many pictures")
	edit.Images = []string{up.picture(f.ulli, 99, 99, "one too many")}
	err := f.svc.Update(ctx, f.ulli, id, edit)
	if got := problems(t, err)["images"]; got != "An entry can show at most 20 pictures." {
		t.Errorf("message = %q", got)
	}
	// Removing one makes room.
	edit.RemoveImages = []int64{f.get(f.ulli, id).Images[3].ID}
	if err := f.svc.Update(ctx, f.ulli, id, edit); err != nil {
		t.Fatalf("replace a picture at the limit: %v", err)
	}
	if n := len(f.get(f.ulli, id).Images); n != MaxImages {
		t.Errorf("pictures = %d, want %d", n, MaxImages)
	}
}

// The file rules of a category are about what people download. Pictures
// have their own rules.
func TestPicturesIgnoreTheFileRulesOfTheCategory(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	f.rules(games, "10", "zip")

	in := input(games, "Strict category")
	in.Images = []string{up.picture(f.ulli, 800, 500, "a picture that is larger than ten bytes")}
	id := f.create(f.ulli, in)
	if got := shapes(f.get(f.ulli, id)); got != "800x500" {
		t.Errorf("pictures = %q", got)
	}
	// The rules still hold for files.
	edit := input(games, "Strict category")
	edit.Uploads = []string{up.staged(f.ulli, "cover.png", "0123456789")}
	if got := problems(t, f.svc.Update(ctx, f.ulli, id, edit))["files"]; !strings.Contains(got, "not allowed in this category") {
		t.Errorf("file message = %q", got)
	}
}

func TestPicturesCountForTheQuota(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	size := int64(len(pictureContent(10, 10, "a")))

	in := input(games, "Ulli's entry")
	in.Images = []string{up.picture(f.ulli, 10, 10, "a")}
	id := f.create(f.ulli, in)
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != size {
		t.Errorf("owner uses %d after attaching, want %d", st.Used, size)
	}

	// The moderator has no quota, but the entry is ulli's.
	f.quota(store.RoleUploader, size+5)
	edit := input(games, "Ulli's entry")
	edit.Images = []string{up.picture(f.mona, 10, 10, "b")}
	err := f.svc.Update(ctx, f.mona, id, edit)
	if got := problems(t, err)["images"]; got != "The owner of this entry does not have enough storage left for these pictures." {
		t.Errorf("message = %q", got)
	}
	// Files and pictures of one form are counted together: each of these
	// would fit alone (3 and 13 bytes into 14), both do not.
	f.quota(store.RoleUploader, size+14)
	file, small := up.staged(f.mona, "a.bin", "123"), up.picture(f.mona, 1, 1, "c")
	edit = input(games, "Ulli's entry")
	edit.Uploads, edit.Images = []string{file}, []string{small}
	errs := problems(t, f.svc.Update(ctx, f.mona, id, edit))
	if errs["files"] != "The owner of this entry does not have enough storage left for these files." || errs["images"] != "" {
		t.Errorf("messages = %v", errs)
	}
	edit = input(games, "Ulli's entry")
	edit.Images = []string{small}
	if err := f.svc.Update(ctx, f.mona, id, edit); err != nil {
		t.Fatalf("the picture alone: %v", err)
	}
	edit = input(games, "Ulli's entry")
	edit.RemoveImages = []int64{f.get(f.ulli, id).Images[1].ID}
	if err := f.svc.Update(ctx, f.mona, id, edit); err != nil {
		t.Fatal(err)
	}
	f.quota(store.RoleUploader, size+5)
	edit = input(games, "Ulli's entry")
	edit.Uploads = []string{up.staged(f.mona, "b.bin", "12345")}
	if err := f.svc.Update(ctx, f.mona, id, edit); err != nil {
		t.Fatalf("a file that fits: %v", err)
	}
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != size+5 {
		t.Errorf("owner uses %d, want %d", st.Used, size+5)
	}
	// Removing the picture frees its space.
	edit = input(games, "Ulli's entry")
	edit.RemoveImages = []int64{f.get(f.ulli, id).Images[0].ID}
	if err := f.svc.Update(ctx, f.ulli, id, edit); err != nil {
		t.Fatal(err)
	}
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != 5 {
		t.Errorf("owner uses %d after removing the picture, want 5", st.Used)
	}
}

func TestWhoMaySeeAPicture(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	open := f.category(0, "Open", store.CategoryInherit)
	members := f.category(0, "Members", store.CategoryMembers)

	people := []struct {
		name    string
		subject authz.Subject
	}{
		{"anonymous", f.anon}, {"viewer", f.viewer}, {"owner", f.ulli}, {"other uploader", f.olga}, {"moderator", f.mona},
	}
	cases := []struct {
		name string
		in   Input
		want string // one letter per person: y or n
	}{
		{"public, published", published(open, "a", store.EntryPublic), "yyyyy"},
		{"unlisted, published", published(open, "b", store.EntryUnlisted), "yyyyy"},
		{"private, published", published(open, "c", store.EntryPrivate), "nnyny"},
		{"draft", func() Input { in := input(open, "d"); in.Visibility = store.EntryPublic; return in }(), "nnyny"},
		{"public in a members category", published(members, "e", store.EntryPublic), "nyyyy"},
	}
	for i, tc := range cases {
		tc.in.Images = []string{up.picture(f.ulli, 10+i, 10, tc.name)}
		id := f.create(f.ulli, tc.in)
		picture := f.get(f.ulli, id).Images[0]
		for j, person := range people {
			got, err := f.svc.Image(ctx, person.subject, id, picture.ID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatalf("%s / %s: %v", tc.name, person.name, err)
			}
			if sees, want := err == nil, tc.want[j] == 'y'; sees != want {
				t.Errorf("%s: %s sees the picture = %v, want %v", tc.name, person.name, sees, want)
			}
			if err == nil && got.BlobHash != picture.BlobHash {
				t.Errorf("%s: got another picture", tc.name)
			}
		}
	}

	// A picture is only found through its own entry: a visible entry does
	// not open the pictures of a hidden one.
	public := published(open, "public", store.EntryPublic)
	public.Images = []string{up.picture(f.ulli, 50, 50, "public")}
	publicID := f.create(f.ulli, public)
	secret := published(open, "secret", store.EntryPrivate)
	secret.Images = []string{up.picture(f.ulli, 60, 60, "secret")}
	secretID := f.create(f.ulli, secret)
	hidden := f.get(f.ulli, secretID).Images[0]
	if _, err := f.svc.Image(ctx, f.anon, publicID, hidden.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a hidden picture was found through a public entry: %v", err)
	}
	if _, err := f.svc.Image(ctx, f.ulli, publicID, 424242); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown picture: %v", err)
	}
	if _, err := f.svc.Image(ctx, f.ulli, 424242, hidden.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown entry: %v", err)
	}
}

func TestDeletingAnEntryReleasesItsPictures(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)

	first := input(games, "First")
	first.Images = []string{up.picture(f.ulli, 10, 10, "shared")}
	firstID := f.create(f.ulli, first)
	// The same picture in a second entry: one content, two references.
	second := input(games, "Second")
	second.Images = []string{up.picture(f.ulli, 10, 10, "shared")}
	secondID := f.create(f.ulli, second)
	hash := f.get(f.ulli, firstID).Images[0].BlobHash
	if refs := up.refs(pictureContent(10, 10, "shared")); refs != 2 {
		t.Fatalf("refs = %d, want 2", refs)
	}

	list, err := f.svc.ImagesOf(ctx, firstID)
	if err != nil || len(list) != 1 || list[0].BlobHash != hash {
		t.Errorf("ImagesOf = %+v (%v)", list, err)
	}
	if err := f.svc.Delete(ctx, f.ulli, firstID); err != nil {
		t.Fatal(err)
	}
	if used, err := f.svc.ImageContentInUse(ctx, hash); err != nil || !used {
		t.Errorf("content in use after deleting one of two entries = %v (%v)", used, err)
	}
	if err := f.svc.Delete(ctx, f.ulli, secondID); err != nil {
		t.Fatal(err)
	}
	if used, err := f.svc.ImageContentInUse(ctx, hash); err != nil || used {
		t.Errorf("content in use after deleting both entries = %v (%v)", used, err)
	}
	if refs := up.refs(pictureContent(10, 10, "shared")); refs != 0 {
		t.Errorf("refs after deleting both entries = %d", refs)
	}
	if st, _ := up.svc.Storage(ctx, f.ulli); st.Used != 0 {
		t.Errorf("storage in use after deleting everything: %d", st.Used)
	}
}

func TestTheContentOfAPictureCannotBeExchanged(t *testing.T) {
	f := newFixture(t)
	up := newPictureUploader(f)
	games := f.category(0, "Games", store.CategoryInherit)
	in := input(games, "Entry")
	in.Images = []string{up.picture(f.ulli, 10, 10, "a"), up.picture(f.ulli, 20, 20, "b")}
	pictures := f.get(f.ulli, f.create(f.ulli, in)).Images
	_, err := f.db.Exec(`UPDATE entry_images SET blob_hash = ? WHERE id = ?`, pictures[1].BlobHash, pictures[0].ID)
	if err == nil || !strings.Contains(err.Error(), "cannot be exchanged") {
		t.Errorf("exchanging the content of a picture: %v", err)
	}
}
