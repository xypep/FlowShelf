package web

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/config"
	"github.com/xypep/flowshelf/internal/store"
)

// jpegPicture is a real JPEG of the given measurements. seed makes
// pictures of the same size differ.
func jpegPicture(t *testing.T, width, height, seed int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x/4 + seed*40), G: uint8(y / 3), B: uint8(90 + seed*25), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func pictureMetadata(filename string) string {
	return metadata(filename) + ",purpose aW1hZ2U=" // "image"
}

func startPicture(c *client, filename string, size int) *httptest.ResponseRecorder {
	return c.tus(http.MethodPost, "/uploads", nil, "Upload-Length", strconv.Itoa(size), "Upload-Metadata", pictureMetadata(filename))
}

// finishedPicture uploads a picture completely and returns the upload ID.
func finishedPicture(t *testing.T, c *client, filename, data string) string {
	t.Helper()
	rec := startPicture(c, filename, len(data))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create picture upload = %d %s", rec.Code, rec.Body.String())
	}
	location := rec.Header().Get("Location")
	if rec := patch(c, location, 0, data); rec.Code != http.StatusNoContent {
		t.Fatalf("upload picture %s = %d %s", filename, rec.Code, rec.Body.String())
	}
	return strings.TrimPrefix(location, "/uploads/")
}

// entryWithPictures files an entry with pictures through the form and
// returns its ID.
func entryWithPictures(t *testing.T, c *client, srv *Server, category int64, title, visibility, action string, pictures ...string) int64 {
	t.Helper()
	form := entryForm(category, title, action)
	form.Set("visibility", visibility)
	form["image"] = pictures
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("create %q = %d %s", title, rec.Code, rec.Body.String())
	}
	return lastEntryID(t, srv)
}

// pictureIDs lists the pictures of an entry in their order.
func pictureIDs(t *testing.T, srv *Server, entryID int64) []int64 {
	t.Helper()
	list, err := srv.entries.ImagesOf(context.Background(), entryID)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, len(list))
	for i, picture := range list {
		ids[i] = picture.ID
	}
	return ids
}

func imageURL(entryID, imageID int64, file string) string {
	return "/e/" + strconv.FormatInt(entryID, 10) + "/images/" + strconv.FormatInt(imageID, 10) + "/" + file
}

// measure asks libvips what a served picture is.
func measure(t *testing.T, data []byte, ending string) (width, height int, loader string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "served."+ending)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	field := func(name string) string {
		out, err := exec.Command("vipsheader", "-f", name, path).Output()
		if err != nil {
			t.Fatalf("vipsheader %s: %v", name, err)
		}
		return strings.TrimSpace(string(out))
	}
	width, _ = strconv.Atoi(field("width"))
	height, _ = strconv.Atoi(field("height"))
	return width, height, field("vips-loader")
}

func TestPictureUploadsOverHTTP(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")

	data := jpegPicture(t, 300, 200, 1)
	id := finishedPicture(t, c, "cover.jpg", data)
	if rec := c.tus(http.MethodHead, "/uploads/"+id, nil); rec.Code != http.StatusOK || rec.Header().Get("Upload-Offset") != strconv.Itoa(len(data)) {
		t.Errorf("finished picture upload: HEAD = %d, offset %s", rec.Code, rec.Header().Get("Upload-Offset"))
	}

	// Refused before a byte is sent: not a picture format, too large.
	rec := startPicture(c, "tool.exe", 100)
	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "Allowed: jpg, jpeg, png, webp, gif, avif.") {
		t.Errorf("wrong ending = %d %q", rec.Code, rec.Body.String())
	}
	rec = startPicture(c, "poster.png", 33<<20)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "32 MB") {
		t.Errorf("too large = %d %q", rec.Code, rec.Body.String())
	}

	// Refused when it turns out not to be a picture: the upload is gone.
	const fake = "<html><script>alert(1)</script></html>"
	rec = startPicture(c, "innocent.png", len(fake))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	rec = patch(c, location, 0, fake)
	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "not a picture that can be shown") {
		t.Errorf("not a picture = %d %q", rec.Code, rec.Body.String())
	}
	if rec := c.tus(http.MethodHead, location, nil); rec.Code != http.StatusNotFound {
		t.Errorf("the refused upload still exists: %d", rec.Code)
	}
	if n := uploadRows(t, srv); n != 1 {
		t.Errorf("uploads = %d, want only the good picture", n)
	}

	// Without the right to upload there are no picture uploads either.
	if rec := startPicture(signedIn(t, srv, "vera"), "a.png", 10); rec.Code != http.StatusForbidden {
		t.Errorf("viewer starts a picture upload: %d", rec.Code)
	}
}

func TestEntryFormOffersPictures(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 5 << 30 })
	cast(t, srv)
	addCategory(t, srv, 0, "Games", store.CategoryInherit)
	body := signedIn(t, srv, "ulli").get("/entries/new").Body.String()
	for _, want := range []string{
		`id="f-images-label"`, `Preview images`, `data-purpose="image"`, `data-field="image"`, `data-list="f-image-list"`,
		`data-rules="f-images-hint"`, `data-max-bytes="33554432"`, `data-max-label="32 MB"`,
		`for="f-images"`, `accept="image/jpeg,image/png,image/webp,image/gif,image/avif"`,
		`JPEG, PNG, WebP, GIF or AVIF, up to 32 MB each. The first picture is the cover.`,
		`id="f-images-status"`,
		`data-paste`, `Paste a screenshot with <kbd>Ctrl</kbd>+<kbd>V</kbd>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %s", want)
		}
	}
	if n := strings.Count(body, `data-dropzone`); n != 2 {
		t.Errorf("dropzones = %d, want one for files and one for pictures", n)
	}
	// Pasting adds pictures, never files: only the picture dropzone takes it.
	if n := strings.Count(body, `data-paste`); n != 1 {
		t.Errorf("dropzones taking pasted pictures = %d, want 1", n)
	}
	if n := strings.Count(body, `/static/js/upload.`); n != 1 {
		t.Errorf("the upload script is loaded %d times", n)
	}
	if strings.Contains(body, `name="images"`) || strings.Contains(body, `multipart/form-data`) {
		t.Error("the form would send picture data itself")
	}

	// A small instance limit also limits pictures.
	small := newTestServer(t, func(c *config.Config) { c.UploadMaxBytes = 4 << 20 })
	cast(t, small)
	addCategory(t, small, 0, "Games", store.CategoryInherit)
	if body := signedIn(t, small, "ulli").get("/entries/new").Body.String(); !strings.Contains(body, "up to 4 MB each") {
		t.Error("the picture hint ignores the instance limit")
	}
}

var (
	sourceTag = regexp.MustCompile(`<source [^>]*>`)
	imgTag    = regexp.MustCompile(`<img [^>]*>`)
	thumbTag  = regexp.MustCompile(`<a class="gallery-thumb[^>]*>`)
)

// gallerySection cuts the gallery out of an entry page.
func gallerySection(t *testing.T, page string) string {
	t.Helper()
	start := strings.Index(page, `id="gallery"`)
	if start < 0 {
		t.Fatal("the page has no gallery")
	}
	section := page[start:]
	return section[:strings.Index(section, "</section>")]
}

func TestPicturesThroughTheEntryForm(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")

	wide := finishedPicture(t, c, "wide.jpg", jpegPicture(t, 1500, 900, 1))
	square := finishedPicture(t, c, "square.jpg", jpegPicture(t, 500, 500, 2))
	id := entryWithPictures(t, c, srv, games, "Castle <b>build</b>", "public", "publish", wide, square)
	srv.background.Wait()
	pictures := pictureIDs(t, srv, id)
	if len(pictures) != 2 {
		t.Fatalf("pictures = %v", pictures)
	}

	// The gallery: the first picture large, both as thumbnails to pick from.
	page := c.get(entryURL(id, "")).Body.String()
	section := gallerySection(t, page)
	sources := sourceTag.FindAllString(section, -1)
	if len(sources) != 2 {
		t.Fatalf("sources = %d, want AVIF and WebP for the large picture", len(sources))
	}
	base := imageURL(id, pictures[0], "")
	wantAVIF := base + "card-320.avif 320w, " + base + "card-640.avif 640w, " + base + "card-960.avif 960w, " + base + "card-1280.avif 1280w"
	if got := attrs(sources[0]); got["type"] != "image/avif" || got["srcset"] != wantAVIF || got["sizes"] == "" {
		t.Errorf("first source = %v", got)
	}
	if got := attrs(sources[1]); got["type"] != "image/webp" || got["srcset"] != strings.ReplaceAll(wantAVIF, ".avif", ".webp") {
		t.Errorf("second source = %v", got)
	}
	imgs := imgTag.FindAllString(section, -1)
	if len(imgs) != 3 {
		t.Fatalf("pictures in the gallery = %d, want the large one and two thumbnails", len(imgs))
	}
	large, first, second := attrs(imgs[0]), attrs(imgs[1]), attrs(imgs[2])
	if large["src"] != imageURL(id, pictures[0], "card-640.webp") || large["width"] != "640" || large["height"] != "400" {
		t.Errorf("large picture = %v", large)
	}
	// The title is text in the description of the picture, never markup.
	if large["alt"] != "Picture 1 of Castle &lt;b&gt;build&lt;/b&gt;" {
		t.Errorf("description = %q", large["alt"])
	}
	if _, lazy := large["loading"]; lazy || first["loading"] != "lazy" || second["loading"] != "lazy" {
		t.Error("the large picture should load at once, the thumbnails when they come into view")
	}
	if first["src"] != imageURL(id, pictures[0], "card-320.webp") || second["src"] != imageURL(id, pictures[1], "card-320.webp") {
		t.Errorf("thumbnails = %q, %q", first["src"], second["src"])
	}
	thumbs := thumbTag.FindAllString(section, -1)
	if len(thumbs) != 2 {
		t.Fatalf("thumbnail links = %d, want one for each picture", len(thumbs))
	}
	one, two := attrs(thumbs[0]), attrs(thumbs[1])
	if one["href"] != entryURL(id, "")+"#gallery" || two["href"] != entryURL(id, "")+"?picture=2#gallery" || two["hx-get"] != entryURL(id, "")+"?picture=2" {
		t.Errorf("thumbnails lead to %q and %q (%q)", one["href"], two["href"], two["hx-get"])
	}
	if !strings.Contains(thumbs[0], `aria-current="true"`) || strings.Contains(thumbs[1], "aria-current") {
		t.Error("the first thumbnail is not the marked one")
	}
	if two["class"] != "gallery-thumb picture-whole" || strings.Count(section, "picture-whole") != 1 {
		t.Error("only the square picture is shown whole")
	}
	if !strings.Contains(section, `href="`+imageURL(id, pictures[0], "full-1920.webp")+`"`) {
		t.Error("the picture does not link to its full size")
	}

	// Picking the second one shows it large, on the same page.
	second2 := c.get(entryURL(id, "") + "?picture=2")
	if second2.Code != http.StatusOK || !strings.Contains(second2.Header().Get("X-Robots-Tag"), "noindex") {
		t.Fatalf("second picture = %d, robots %q", second2.Code, second2.Header().Get("X-Robots-Tag"))
	}
	section = gallerySection(t, second2.Body.String())
	sources = sourceTag.FindAllString(section, -1)
	// The square picture is smaller than the larger boxes and is not cut:
	// only the sizes that differ are offered.
	base = imageURL(id, pictures[1], "")
	// They are described by the width of the box they fill, not their own.
	if got := attrs(sources[0])["srcset"]; got != base+"card-320.avif 320w, "+base+"card-640.avif 640w, "+base+"card-960.avif 800w" {
		t.Errorf("srcset of the square picture = %q", got)
	}
	if large := attrs(imgTag.FindString(section)); large["alt"] != "Picture 2 of Castle &lt;b&gt;build&lt;/b&gt;" {
		t.Errorf("description of the second picture = %q", large["alt"])
	}
	if !strings.Contains(section, `class="picture gallery-main picture-whole"`) || !strings.Contains(section, `href="`+imageURL(id, pictures[1], "full-1920.webp")+`"`) {
		t.Error("the square picture is not shown whole or does not link to its full size")
	}
	thumbs = thumbTag.FindAllString(section, -1)
	if strings.Contains(thumbs[0], "aria-current") || !strings.Contains(thumbs[1], `aria-current="true"`) {
		t.Error("the second thumbnail is not the marked one")
	}
	// A number that names no picture shows the first one.
	for _, wrong := range []string{"0", "3", "-1", "x", "2x"} {
		rec := c.get(entryURL(id, "") + "?picture=" + wrong)
		if rec.Code != http.StatusOK || !strings.Contains(gallerySection(t, rec.Body.String()), `alt="Picture 1 of `) {
			t.Errorf("picture=%s: %d, not the first picture", wrong, rec.Code)
		}
	}
	if strings.Contains(page, "wide.jpg") || strings.Contains(page, "square.jpg") {
		t.Error("file names of pictures are shown")
	}
	if strings.Contains(page, `id="versions-h"`) {
		t.Error("pictures are listed as files")
	}

	// The edit form: both pictures with a thumbnail, a cover choice and a
	// way to remove each.
	edit := c.get(entryURL(id, "edit")).Body.String()
	var covers, removes []map[string]string
	for _, tag := range inputTag.FindAllString(edit, -1) {
		switch attrs(tag)["name"] {
		case "cover":
			a := attrs(tag)
			a["checked"] = strconv.FormatBool(strings.Contains(tag, " checked"))
			covers = append(covers, a)
		case "remove_image":
			if strings.Contains(tag, " checked") {
				t.Error("a picture is marked for removal without anyone asking")
			}
			removes = append(removes, attrs(tag))
		}
	}
	if len(covers) != 2 || len(removes) != 2 {
		t.Fatalf("edit form: %d cover choices, %d removals", len(covers), len(removes))
	}
	if covers[0]["checked"] != "true" || covers[1]["checked"] != "false" || covers[0]["value"] != strconv.FormatInt(pictures[0], 10) {
		t.Errorf("cover choices = %v", covers)
	}
	for _, want := range []string{"1500 × 900 px", "500 × 500 px", `class="picture-thumb"`, `class="picture-thumb picture-whole"`, imageURL(id, pictures[1], "card-320.avif")} {
		if !strings.Contains(edit, want) {
			t.Errorf("edit form lacks %q", want)
		}
	}

	// The second picture becomes the cover, a third one is added.
	third := finishedPicture(t, c, "third.jpg", jpegPicture(t, 800, 500, 3))
	form := entryForm(games, "Castle", "publish")
	form.Set("visibility", "public")
	form.Set("cover", strconv.FormatInt(pictures[1], 10))
	form["image"] = []string{third}
	if rec := c.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	srv.background.Wait()
	after := pictureIDs(t, srv, id)
	if len(after) != 3 || after[0] != pictures[1] || after[1] != pictures[0] {
		t.Fatalf("order after choosing the cover = %v (were %v)", after, pictures)
	}
	if rec := c.tus(http.MethodHead, "/uploads/"+third, nil); rec.Code != http.StatusNotFound {
		t.Errorf("an attached picture upload still exists as an upload: %d", rec.Code)
	}

	// Remove the first two; with one picture left there is nothing to choose.
	form = entryForm(games, "Castle", "publish")
	form.Set("visibility", "public")
	form["remove_image"] = []string{strconv.FormatInt(pictures[0], 10), strconv.FormatInt(pictures[1], 10)}
	if rec := c.post(entryURL(id, ""), form); rec.Code != http.StatusSeeOther {
		t.Fatalf("remove = %d", rec.Code)
	}
	if left := pictureIDs(t, srv, id); len(left) != 1 || left[0] != after[2] {
		t.Errorf("pictures after removing two = %v", left)
	}
	if edit := c.get(entryURL(id, "edit")).Body.String(); strings.Contains(edit, `name="cover"`) || !strings.Contains(edit, `name="remove_image"`) {
		t.Error("with one picture: no cover choice, but a way to remove it")
	}
	if rec := c.get(imageURL(id, pictures[0], "card-320.webp")); rec.Code != http.StatusNotFound {
		t.Errorf("a removed picture is still served: %d", rec.Code)
	}
}

func TestPreviewsAreServedInEverySizeAndFormat(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	original := jpegPicture(t, 2400, 1600, 1)
	id := entryWithPictures(t, c, srv, games, "Sizes", "public", "publish", finishedPicture(t, c, "big.jpg", original))
	srv.background.Wait()
	picture := pictureIDs(t, srv, id)[0]

	sizes := map[string][2]int{
		"card-320": {320, 200}, "card-640": {640, 400}, "card-960": {960, 600}, "card-1280": {1280, 800},
		"full-960": {960, 640}, "full-1920": {1920, 1280},
	}
	loaders := map[string]string{"avif": "heifload", "webp": "webpload"}
	for name, want := range sizes {
		for ending, loader := range loaders {
			rec := c.get(imageURL(id, picture, name+"."+ending))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s.%s = %d", name, ending, rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != "image/"+ending {
				t.Errorf("%s.%s: Content-Type = %q", name, ending, got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "private, max-age=31536000, immutable" {
				t.Errorf("%s.%s: Cache-Control = %q", name, ending, got)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("%s.%s: X-Content-Type-Options = %q", name, ending, got)
			}
			w, h, got := measure(t, rec.Body.Bytes(), ending)
			if w != want[0] || h != want[1] || !strings.HasPrefix(got, loader) {
				t.Errorf("%s.%s is %dx%d (%s), want %dx%d (%s)", name, ending, w, h, got, want[0], want[1], loader)
			}
			if rec.Body.Len() >= len(original) {
				t.Errorf("%s.%s has %d bytes, the original %d", name, ending, rec.Body.Len(), len(original))
			}
		}
	}

	// Nothing else is served under these addresses, least of all the original.
	for _, file := range []string{
		"original.jpg", "big.jpg", "full-1920.jpg", "card-640.png", "card-640", "card-640.", ".webp", "card-641.webp",
		"card-640.webp.jpg", "CARD-640.WEBP", "full-3840.avif", "..%2f..%2fflowshelf.db",
	} {
		if rec := c.get(imageURL(id, picture, file)); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", file, rec.Code)
		}
	}
	for _, target := range []string{
		imageURL(id, 9999, "card-640.webp"), imageURL(9999, picture, "card-640.webp"),
		"/e/" + strconv.FormatInt(id, 10) + "/images/abc/card-640.webp", "/e/x/images/1/card-640.webp",
		imageURL(id, -1, "card-640.webp"),
	} {
		if rec := c.get(target); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", target, rec.Code)
		}
	}
	// Ranges work, so a slow connection can continue a large picture.
	rec := c.get(imageURL(id, picture, "full-1920.webp"), "Range", "bytes=0-99")
	if rec.Code != http.StatusPartialContent || rec.Body.Len() != 100 {
		t.Errorf("range request = %d with %d bytes", rec.Code, rec.Body.Len())
	}
}

func TestPreviewsAreMadeInTheBackgroundAndCleanedUp(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	id := entryWithPictures(t, c, srv, games, "Warm", "private", "draft", finishedPicture(t, c, "a.jpg", jpegPicture(t, 640, 400, 1)))
	srv.background.Wait()

	list, err := srv.entries.ImagesOf(context.Background(), id)
	if err != nil || len(list) != 1 {
		t.Fatalf("pictures = %v (%v)", list, err)
	}
	hash := list[0].BlobHash
	dir := filepath.Join(srv.cfg.DataDir, "cache", "images", hash[:2], hash)
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("previews were not made after saving: %v", err)
	}
	if len(files) != 12 {
		t.Errorf("previews = %d, want 6 sizes in 2 formats", len(files))
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".") {
			t.Errorf("temporary file left: %s", file.Name())
		}
	}

	// Housekeeping keeps the previews of pictures that are shown …
	srv.housekeeping(context.Background())
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("housekeeping removed previews that are in use: %v", err)
	}
	// … and a lost cache is rebuilt on demand.
	if err := os.RemoveAll(filepath.Join(srv.cfg.DataDir, "cache", "images")); err != nil {
		t.Fatal(err)
	}
	if rec := c.get(imageURL(id, list[0].ID, "card-320.webp")); rec.Code != http.StatusOK {
		t.Fatalf("preview after losing the cache = %d", rec.Code)
	}
	// Once the entry is deleted, its previews go with the next housekeeping.
	if rec := c.post(entryURL(id, "delete"), url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	srv.housekeeping(context.Background())
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("previews of a deleted entry are still there (%v)", err)
	}
}

func TestWhoGetsThePicturesOfAnEntry(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	family := addCategory(t, srv, 0, "Family", store.CategoryRoles, store.RoleCustom1)
	ulli := signedIn(t, srv, "ulli")
	admin := signedIn(t, srv, adminName)

	type shown struct{ entry, picture int64 }
	file := func(c *client, category int64, title, visibility, action string, seed int) shown {
		id := entryWithPictures(t, c, srv, category, title, visibility, action, finishedPicture(t, c, title+".jpg", jpegPicture(t, 64, 40, seed)))
		return shown{id, pictureIDs(t, srv, id)[0]}
	}
	pictures := map[string]shown{
		"public":   file(ulli, open, "public", "public", "publish", 1),
		"unlisted": file(ulli, open, "unlisted", "unlisted", "publish", 2),
		"private":  file(ulli, open, "private", "private", "publish", 3),
		"draft":    file(ulli, open, "draft", "public", "draft", 4),
		"family":   file(admin, family, "family", "public", "publish", 5),
	}
	srv.background.Wait()
	want := map[string]map[string]int{
		"vera":    {"public": 200, "unlisted": 200, "private": 404, "draft": 404, "family": 404},
		"olga":    {"public": 200, "unlisted": 200, "private": 404, "draft": 404, "family": 404},
		"ulli":    {"public": 200, "unlisted": 200, "private": 200, "draft": 200, "family": 404},
		"mona":    {"public": 200, "unlisted": 200, "private": 200, "draft": 200, "family": 404},
		adminName: {"public": 200, "unlisted": 200, "private": 200, "draft": 200, "family": 200},
	}
	for name, expectations := range want {
		c := signedIn(t, srv, name)
		for kind, status := range expectations {
			p := pictures[kind]
			rec := c.get(imageURL(p.entry, p.picture, "card-320.webp"))
			if rec.Code != status {
				t.Errorf("%s asks for the picture of the %s entry: %d, want %d", name, kind, rec.Code, status)
			}
			if status != http.StatusOK && strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
				t.Errorf("%s got picture data of the %s entry", name, kind)
			}
		}
	}
	// A picture is only served through its own entry.
	hidden, public := pictures["private"], pictures["public"]
	if rec := signedIn(t, srv, "vera").get(imageURL(public.entry, hidden.picture, "card-320.webp")); rec.Code != http.StatusNotFound {
		t.Errorf("a hidden picture through a public entry: %d", rec.Code)
	}
	// Private instance: without an account every address leads to sign-in.
	anon := newClient(t, srv.Handler())
	for kind, p := range pictures {
		if rec := anon.get(imageURL(p.entry, p.picture, "card-320.webp")); rec.Code != http.StatusSeeOther {
			t.Errorf("anonymous asks for the picture of the %s entry on a private instance: %d", kind, rec.Code)
		}
	}
}

func TestPublicInstanceServesPicturesOfPublicEntriesToVisitors(t *testing.T) {
	srv := newTestServer(t, publicAccess)
	cast(t, srv)
	open := addCategory(t, srv, 0, "Open", store.CategoryInherit)
	members := addCategory(t, srv, 0, "Members", store.CategoryMembers)
	ulli := signedIn(t, srv, "ulli")
	file := func(category int64, title, visibility, action string, seed int) string {
		id := entryWithPictures(t, ulli, srv, category, title, visibility, action, finishedPicture(t, ulli, title+".jpg", jpegPicture(t, 64, 40, seed)))
		return imageURL(id, pictureIDs(t, srv, id)[0], "card-320.avif")
	}
	want := map[string]int{
		file(open, "public", "public", "publish", 1):     200,
		file(open, "unlisted", "unlisted", "publish", 2): 200,
		file(open, "private", "private", "publish", 3):   404,
		file(open, "draft", "public", "draft", 4):        404,
		file(members, "members", "public", "publish", 5): 404,
	}
	srv.background.Wait()
	anon := newClient(t, srv.Handler())
	for target, status := range want {
		if rec := anon.get(target); rec.Code != status {
			t.Errorf("visitor asks for %s: %d, want %d", target, rec.Code, status)
		}
	}
}

func TestRejectedEntryFormKeepsFinishedPictures(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	games := addCategory(t, srv, 0, "Games", store.CategoryInherit)
	c := signedIn(t, srv, "ulli")
	done := finishedPicture(t, c, "keep-me.jpg", jpegPicture(t, 64, 40, 1))
	foreign := finishedPicture(t, signedIn(t, srv, "olga"), "olgas.jpg", jpegPicture(t, 64, 40, 2))
	asFile := finishedUpload(t, c, "file.jpg", jpegPicture(t, 64, 40, 3))

	form := entryForm(games, "", "draft") // no title
	form["image"] = []string{done, foreign, asFile}
	rec := c.post("/entries", form)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="image" value="`+done+`"`) || !strings.Contains(body, "keep-me.jpg") {
		t.Error("the finished picture is not kept in the form")
	}
	if !strings.Contains(body, `data-upload-remove="`+done+`"`) || !strings.Contains(body, "Remove picture") {
		t.Error("the kept picture cannot be removed")
	}
	for name, id := range map[string]string{"foreign": foreign, "file": asFile} {
		if strings.Contains(body, id) {
			t.Errorf("the %s upload is carried along as a picture", name)
		}
	}
	if strings.Contains(body, "olgas.jpg") {
		t.Error("the name of someone else's upload is shown")
	}
	if !strings.Contains(body, `id="f-images-error"`) || !strings.Contains(body, "An uploaded picture is no longer available. Add it again.") {
		t.Error("the picture problem is not reported")
	}
	if n := countEntries(t, srv); n != 0 {
		t.Errorf("entries = %d, want none", n)
	}

	form.Set("title", "Now complete")
	form["image"] = []string{done}
	if rec := c.post("/entries", form); rec.Code != http.StatusSeeOther {
		t.Fatalf("second attempt = %d", rec.Code)
	}
	srv.background.Wait()
	if n := len(pictureIDs(t, srv, lastEntryID(t, srv))); n != 1 {
		t.Errorf("pictures of the saved entry = %d", n)
	}
}

func TestPictureFormNeedsTheCSRFToken(t *testing.T) {
	srv := newTestServer(t)
	cast(t, srv)
	c := signedIn(t, srv, "ulli")
	req := httptest.NewRequest(http.MethodPost, "/uploads", nil)
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set("Upload-Length", "10")
	req.Header.Set("Upload-Metadata", pictureMetadata("a.png"))
	if rec := c.do(req); rec.Code != http.StatusForbidden {
		t.Errorf("picture upload without the CSRF token = %d", rec.Code)
	}
	if n := uploadRows(t, srv); n != 0 {
		t.Errorf("uploads = %d", n)
	}
}
