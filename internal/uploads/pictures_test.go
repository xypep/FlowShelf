package uploads

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/xypep/flowshelf/internal/authz"
	"github.com/xypep/flowshelf/internal/images"
	"github.com/xypep/flowshelf/internal/store"
)

// withPictures gives the fixture's service the real picture check (libvips).
func (f *fixture) withPictures() {
	f.t.Helper()
	pictures := images.New(f.t.TempDir())
	if err := pictures.Available(); err != nil {
		f.t.Fatalf("these tests need the libvips tools: %v", err)
	}
	f.svc.AcceptPictures(pictures)
}

// jpegData is a small real JPEG of the given measurements.
func jpegData(t *testing.T, width, height int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 3), G: uint8(y * 5), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func (f *fixture) row(id string) store.Upload {
	f.t.Helper()
	row, err := store.New(f.db).GetUpload(ctx, id)
	if err != nil {
		f.t.Fatalf("load upload row: %v", err)
	}
	return row
}

func (f *fixture) blobCount() int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM blobs`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) uploadRows() int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM uploads`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestPictureUploadIsMeasured(t *testing.T) {
	f := newFixture(t)
	f.withPictures()
	data := jpegData(t, 120, 80)
	up, err := f.svc.CreatePicture(ctx, f.ulli, "Cover.JPG", int64(len(data)))
	if err != nil {
		t.Fatalf("create picture upload: %v", err)
	}
	if up.Kind != KindImage || up.Complete {
		t.Fatalf("new picture upload = %+v", up)
	}
	// In two pieces, like any other upload.
	half := len(data) / 2
	f.append(f.ulli, up.ID, 0, data[:half])
	done := f.append(f.ulli, up.ID, int64(half), data[half:])
	if !done.Complete || done.ContentType != "image/jpeg" {
		t.Fatalf("finished picture upload = %+v", done)
	}
	row := f.row(up.ID)
	if row.Kind != KindImage || row.Width == nil || row.Height == nil || *row.Width != 120 || *row.Height != 80 {
		t.Errorf("stored measurements = %v x %v (kind %q), want 120 x 80", row.Width, row.Height, row.Kind)
	}
	if got := f.content(done.BlobHash); got != data {
		t.Error("the stored original differs from what was uploaded")
	}
}

func TestFileUploadsStayFiles(t *testing.T) {
	f := newFixture(t)
	f.withPictures()
	data := jpegData(t, 40, 40)
	up := f.create(f.ulli, "picture.jpg", int64(len(data)))
	done := f.append(f.ulli, up.ID, 0, data)
	row := f.row(done.ID)
	if done.Kind != KindFile || row.Width != nil || row.Height != nil {
		t.Errorf("a file upload of a picture = kind %q, %v x %v; want a plain file", done.Kind, row.Width, row.Height)
	}
}

func TestWhatIsNotAPictureIsRemoved(t *testing.T) {
	f := newFixture(t)
	f.withPictures()
	cases := map[string]string{
		"text with a picture name": "This is not a picture, whatever its name says.",
		"broken picture":           jpegData(t, 64, 64)[:200],
		"script":                   "<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			blobs := f.blobCount()
			up, err := f.svc.CreatePicture(ctx, f.ulli, "holiday.png", int64(len(data)))
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			_, err = f.svc.Append(ctx, f.ulli, up.ID, 0, strings.NewReader(data))
			message := wantRule(t, err, ErrNotAPicture)
			if !strings.Contains(message, "not a picture") || !strings.Contains(message, "JPEG, PNG, WebP, GIF or AVIF") {
				t.Errorf("message = %q", message)
			}
			if _, err := f.svc.Get(ctx, f.ulli, up.ID); !errors.Is(err, ErrNotFound) {
				t.Errorf("the refused upload still exists: %v", err)
			}
			if got := f.blobCount(); got != blobs {
				t.Errorf("the refused data reached the store: %d contents, were %d", got, blobs)
			}
			if left := f.tempFiles(); len(left) != 0 {
				t.Errorf("temporary files left: %v", left)
			}
		})
	}
}

func TestEmptyPictureIsRefused(t *testing.T) {
	f := newFixture(t)
	f.withPictures()
	_, err := f.svc.CreatePicture(ctx, f.ulli, "nothing.png", 0)
	wantRule(t, err, ErrNotAPicture)
	if n := f.uploadRows(); n != 0 {
		t.Errorf("%d uploads left after an empty picture", n)
	}
}

func TestPictureRules(t *testing.T) {
	f := newFixture(t)
	f.withPictures()

	// Only picture formats, whatever the category would allow for files.
	for _, name := range []string{"archive.zip", "page.html", "vector.svg", "noending", "movie.mp4", "photo.heic"} {
		_, err := f.svc.CreatePicture(ctx, f.ulli, name, 10)
		message := wantRule(t, err, ErrTypeNotAllowed)
		if !strings.Contains(message, "jpg, jpeg, png, webp, gif, avif") {
			t.Errorf("%s: message = %q", name, message)
		}
	}
	for _, name := range []string{"a.jpg", "b.JPEG", "c.png", "d.webp", "e.gif", "f.avif"} {
		if _, err := f.svc.CreatePicture(ctx, f.ulli, name, 10); err != nil {
			t.Errorf("%s was refused: %v", name, err)
		}
	}

	// Pictures have a limit of their own, below the one for files …
	if f.svc.PictureRules().MaxBytes != PictureMaxBytes {
		t.Fatalf("picture limit = %d, want %d", f.svc.PictureRules().MaxBytes, PictureMaxBytes)
	}
	if _, err := f.svc.CreatePicture(ctx, f.ulli, "big.png", PictureMaxBytes); err != nil {
		t.Errorf("a picture at the limit was refused: %v", err)
	}
	_, err := f.svc.CreatePicture(ctx, f.ulli, "huge.png", PictureMaxBytes+1)
	if message := wantRule(t, err, ErrTooLarge); !strings.Contains(message, "32 MB") {
		t.Errorf("message = %q", message)
	}

	// … unless files are limited even more.
	small := NewService(f.db, f.files, 1<<20)
	small.AcceptPictures(f.svc.pictures)
	if small.PictureRules().MaxBytes != 1<<20 {
		t.Errorf("picture limit on a small instance = %d", small.PictureRules().MaxBytes)
	}
	_, err = small.CreatePicture(ctx, f.ulli, "big.png", 1<<20+1)
	wantRule(t, err, ErrTooLarge)
}

func TestPictureUploadsNeedTheRightToUpload(t *testing.T) {
	f := newFixture(t)
	f.withPictures()
	for name, subject := range map[string]authz.Subject{"visitor": f.anon, "viewer": f.viewer} {
		if _, err := f.svc.CreatePicture(ctx, subject, "a.png", 10); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: err = %v, want ErrForbidden", name, err)
		}
	}
	// Someone else's picture upload does not exist.
	up, err := f.svc.CreatePicture(ctx, f.ulli, "a.png", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Append(ctx, f.olga, up.ID, 0, strings.NewReader("x")); !errors.Is(err, ErrNotFound) {
		t.Errorf("appending to someone else's picture upload: %v", err)
	}
}

func TestPicturesCountForTheQuota(t *testing.T) {
	f := newFixture(t)
	f.withPictures()
	f.setQuota(store.RoleUploader, 1000)
	if _, err := f.svc.CreatePicture(ctx, f.ulli, "a.png", 600); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.CreatePicture(ctx, f.ulli, "b.png", 600)
	wantRule(t, err, ErrQuotaExceeded)
	// A file competes for the same space.
	_, err = f.svc.Create(ctx, f.ulli, "c.zip", 600)
	wantRule(t, err, ErrQuotaExceeded)
}

func TestWithoutTheConverterPicturesAreRefused(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.CreatePicture(ctx, f.ulli, "a.png", 10)
	if message := wantRule(t, err, ErrNoPictures); message != "Pictures cannot be added on this server." {
		t.Errorf("message = %q", message)
	}
	// Files still work.
	if _, err := f.svc.Create(ctx, f.ulli, "a.png", 10); err != nil {
		t.Errorf("file upload without the converter: %v", err)
	}
	// A converter that is not installed counts the same.
	f.svc.AcceptPictures(missingConverter{})
	_, err = f.svc.CreatePicture(ctx, f.ulli, "a.png", 10)
	wantRule(t, err, ErrNoPictures)
}

type missingConverter struct{}

func (missingConverter) Available() error { return images.ErrUnavailable }
func (missingConverter) Probe(context.Context, string) (images.Info, error) {
	return images.Info{}, images.ErrUnavailable
}
