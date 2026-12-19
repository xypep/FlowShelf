package images

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

// newService returns a Service on a fresh cache. The tests need the real
// libvips tools: without them the pipeline cannot be checked at all.
func newService(t *testing.T) *Service {
	t.Helper()
	s := New(filepath.Join(t.TempDir(), "cache"))
	if err := s.Available(); err != nil {
		t.Fatalf("%v (install libvips-tools to run the image tests)", err)
	}
	return s
}

// picture paints a test image with some structure in it, so encoders and
// the attention crop have something to work with.
func picture(width, height int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 255 / width), G: uint8(y * 255 / height), B: uint8((x/16 + y/16) % 2 * 200), A: 255,
			})
		}
	}
	return img
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func jpegBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, picture(width, height), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegFile(t *testing.T, width, height int) string {
	t.Helper()
	return write(t, "photo.jpg", jpegBytes(t, width, height))
}

func pngFile(t *testing.T, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return write(t, "picture.png", buf.Bytes())
}

// source probes a file and wraps it as a Source with a key of its own.
func source(t *testing.T, s *Service, key, path string) Source {
	t.Helper()
	info, err := s.Probe(ctx, path)
	if err != nil {
		t.Fatalf("probe %s: %v", path, err)
	}
	return Source{Key: key, Path: path, Info: info}
}

const (
	keyA = "aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11"
	keyB = "bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22bb22"
)

// sizeOf makes a rendition and returns its real pixel size.
func sizeOf(t *testing.T, s *Service, src Source, v Variant, f Format) (int, int) {
	t.Helper()
	path, err := s.Rendition(ctx, src, v, f)
	if err != nil {
		t.Fatalf("%s.%s: %v", v.Name, f, err)
	}
	if !strings.HasSuffix(path, v.Name+"."+string(f)) {
		t.Fatalf("path = %s", path)
	}
	info, err := s.Probe(ctx, path)
	if err != nil {
		t.Fatalf("probe %s: %v", path, err)
	}
	return info.Width, info.Height
}

// header returns everything libvips knows about a file, metadata included.
func header(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("vipsheader", "-a", path).Output()
	if err != nil {
		t.Fatalf("vipsheader %s: %v", path, err)
	}
	return string(out)
}

// ---- Sizes -------------------------------------------------------------------

func TestEverySizeInBothFormats(t *testing.T) {
	s := newService(t)
	src := source(t, s, keyA, jpegFile(t, 3000, 2000))
	if src.Width != 3000 || src.Height != 2000 {
		t.Fatalf("probe = %+v", src.Info)
	}
	want := map[string][2]int{
		"card-320": {320, 200}, "card-640": {640, 400}, "card-960": {960, 600}, "card-1280": {1280, 800},
		"full-960": {960, 640}, "full-1920": {1920, 1280},
	}
	if len(want) != len(Variants) {
		t.Fatalf("the test knows %d variants, the package has %d", len(want), len(Variants))
	}
	for _, v := range Variants {
		for _, f := range Formats {
			w, h := sizeOf(t, s, src, v, f)
			if got := [2]int{w, h}; got != want[v.Name] {
				t.Errorf("%s.%s is %dx%d, want %v", v.Name, f, w, h, want[v.Name])
			}
			path, _ := s.Rendition(ctx, src, v, f)
			loader := map[Format]string{AVIF: "heifload", WebP: "webpload"}[f]
			if head := header(t, path); !strings.Contains(head, "vips-loader: "+loader) {
				t.Errorf("%s.%s is not a %s file:\n%s", v.Name, f, f, head)
			}
		}
	}
}

func TestCardsAreCutTo16By10(t *testing.T) {
	s := newService(t)
	cases := []struct {
		name          string
		width, height int
		want          [2]int // card-640
	}{
		{"3:2 photo", 1500, 1000, [2]int{640, 400}},
		{"4:3 photo", 1600, 1200, [2]int{640, 400}},
		{"16:9 screenshot", 1920, 1080, [2]int{640, 400}},
		{"panorama", 3000, 600, [2]int{640, 400}},
		{"exactly 16:10", 1280, 800, [2]int{640, 400}},
	}
	for i, tc := range cases {
		src := source(t, s, strings.Repeat("c", 16)+strings.Repeat(string(rune('0'+i)), 8), jpegFile(t, tc.width, tc.height))
		if Whole(src.Width, src.Height) {
			t.Errorf("%s counts as a picture to leave whole", tc.name)
		}
		w, h := sizeOf(t, s, src, Card640, WebP)
		if got := [2]int{w, h}; got != tc.want {
			t.Errorf("%s (%dx%d): card-640 is %dx%d, want %v", tc.name, tc.width, tc.height, w, h, tc.want)
		}
	}
}

func TestSquareAndPortraitPicturesStayWhole(t *testing.T) {
	s := newService(t)
	cases := []struct {
		name          string
		width, height int
		card, full    [2]int // card-640, full-960
	}{
		{"square cover", 1000, 1000, [2]int{400, 400}, [2]int{960, 960}},
		{"portrait poster", 1000, 1500, [2]int{267, 400}, [2]int{640, 960}},
		{"5:4", 1250, 1000, [2]int{500, 400}, [2]int{960, 768}},
	}
	for i, tc := range cases {
		src := source(t, s, strings.Repeat("d", 16)+strings.Repeat(string(rune('0'+i)), 8), jpegFile(t, tc.width, tc.height))
		if !Whole(src.Width, src.Height) {
			t.Errorf("%s would be cut to 16:10", tc.name)
		}
		if w, h := sizeOf(t, s, src, Card640, WebP); [2]int{w, h} != tc.card {
			t.Errorf("%s: card-640 is %dx%d, want %v", tc.name, w, h, tc.card)
		}
		if w, h := sizeOf(t, s, src, Full960, AVIF); [2]int{w, h} != tc.full {
			t.Errorf("%s: full-960 is %dx%d, want %v", tc.name, w, h, tc.full)
		}
	}
}

func TestSmallPicturesAreNeverEnlarged(t *testing.T) {
	s := newService(t)
	src := source(t, s, keyA, jpegFile(t, 400, 250))
	for _, v := range Variants {
		w, h := sizeOf(t, s, src, v, WebP)
		if v.Name == "card-320" {
			if w != 320 || h != 200 {
				t.Errorf("card-320 is %dx%d, want 320x200", w, h)
			}
			continue
		}
		if w != 400 || h != 250 {
			t.Errorf("%s is %dx%d, want the original 400x250", v.Name, w, h)
		}
	}
}

// ---- Metadata ----------------------------------------------------------------

// withEXIF inserts an EXIF block into a JPEG: orientation 6 (the camera was
// held upright), a camera model and a GPS position.
func withEXIF(t *testing.T, jpegData []byte) []byte {
	t.Helper()
	le := binary.LittleEndian
	var tiff bytes.Buffer
	tiff.WriteString("II")
	binary.Write(&tiff, le, uint16(42))
	binary.Write(&tiff, le, uint32(8)) // IFD0 follows the header
	entry := func(tag, typ uint16, count, value uint32) {
		binary.Write(&tiff, le, tag)
		binary.Write(&tiff, le, typ)
		binary.Write(&tiff, le, count)
		binary.Write(&tiff, le, value)
	}
	const model = "FlowShelfCam X1\x00"
	// IFD0: 3 entries = 2 + 3*12 + 4 bytes, starting at 8.
	modelAt := uint32(8 + 2 + 3*12 + 4)
	gpsAt := modelAt + uint32(len(model))
	binary.Write(&tiff, le, uint16(3))
	entry(0x0110, 2, uint32(len(model)), modelAt) // Model
	entry(0x0112, 3, 1, 6)                        // Orientation: rotate 90° clockwise to show
	entry(0x8825, 4, 1, gpsAt)                    // GPS IFD
	binary.Write(&tiff, le, uint32(0))
	tiff.WriteString(model)
	// GPS IFD: latitude ref + latitude (3 rationals behind the IFD).
	latAt := gpsAt + 2 + 2*12 + 4
	binary.Write(&tiff, le, uint16(2))
	entry(0x0001, 2, 2, uint32('N'))
	entry(0x0002, 5, 3, latAt)
	binary.Write(&tiff, le, uint32(0))
	for _, r := range [][2]uint32{{52, 1}, {31, 1}, {1234, 100}} {
		binary.Write(&tiff, le, r[0])
		binary.Write(&tiff, le, r[1])
	}

	var out bytes.Buffer
	out.Write(jpegData[:2]) // SOI
	out.Write([]byte{0xFF, 0xE1})
	binary.Write(&out, binary.BigEndian, uint16(2+6+tiff.Len()))
	out.WriteString("Exif\x00\x00")
	out.Write(tiff.Bytes())
	out.Write(jpegData[2:])
	return out.Bytes()
}

func TestMetadataIsRemovedAndThePictureTurnedUpright(t *testing.T) {
	s := newService(t)
	path := write(t, "camera.jpg", withEXIF(t, jpegBytes(t, 2000, 1500)))
	// The sample really carries what must not survive.
	original := header(t, path)
	for _, want := range []string{"FlowShelfCam X1", "GPSLatitude", "orientation: 6"} {
		if !strings.Contains(original, want) {
			t.Fatalf("sample picture lacks %q:\n%s", want, original)
		}
	}

	// Stored on its side as 2000x1500, shown as 1500x2000.
	src := source(t, s, keyA, path)
	if src.Width != 1500 || src.Height != 2000 {
		t.Errorf("probe = %dx%d, want the upright 1500x2000", src.Width, src.Height)
	}
	for _, f := range Formats {
		if w, h := sizeOf(t, s, src, Full960, f); w != 720 || h != 960 {
			t.Errorf("full-960.%s is %dx%d, want 720x960 (upright)", f, w, h)
		}
		for _, v := range []Variant{Full960, Card640} {
			out, err := s.Rendition(ctx, src, v, f)
			if err != nil {
				t.Fatal(err)
			}
			head := strings.ToLower(header(t, out))
			for _, unwanted := range []string{"exif", "gps", "flowshelfcam", "xmp", "iptc", "orientation: 6"} {
				if strings.Contains(head, unwanted) {
					t.Errorf("%s.%s still has %q in its metadata", v.Name, f, unwanted)
				}
			}
			raw, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			for _, unwanted := range []string{"FlowShelfCam", "Exif"} {
				if bytes.Contains(raw, []byte(unwanted)) {
					t.Errorf("%s.%s contains the bytes %q", v.Name, f, unwanted)
				}
			}
		}
	}
}

// ---- Other inputs ---------------------------------------------------------------

func TestTransparencyAndAnimationAreHandled(t *testing.T) {
	s := newService(t)
	// PNG with a transparent half.
	img := picture(800, 500)
	for y := 0; y < 500; y++ {
		for x := 0; x < 400; x++ {
			img.SetNRGBA(x, y, color.NRGBA{})
		}
	}
	src := source(t, s, keyA, pngFile(t, img))
	for _, f := range Formats {
		out, err := s.Rendition(ctx, src, Card320, f)
		if err != nil {
			t.Fatalf("png to %s: %v", f, err)
		}
		if head := header(t, out); !strings.Contains(head, "bands: 4") {
			t.Errorf("%s lost the transparency:\n%s", f, head)
		}
	}

	// An animated GIF gives a still picture of its first frame.
	palette := color.Palette{color.Black, color.White, color.RGBA{200, 0, 0, 255}}
	anim := &gif.GIF{}
	for frame := 0; frame < 3; frame++ {
		p := image.NewPaletted(image.Rect(0, 0, 480, 300), palette)
		for i := range p.Pix {
			p.Pix[i] = uint8((i/7 + frame) % 3)
		}
		anim.Image = append(anim.Image, p)
		anim.Delay = append(anim.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		t.Fatal(err)
	}
	gifSrc := source(t, s, keyB, write(t, "anim.gif", buf.Bytes()))
	if gifSrc.Width != 480 || gifSrc.Height != 300 {
		t.Errorf("gif probe = %+v", gifSrc.Info)
	}
	if w, h := sizeOf(t, s, gifSrc, Card320, WebP); w != 320 || h != 200 {
		t.Errorf("gif card-320 is %dx%d", w, h)
	}
	out, _ := s.Rendition(ctx, gifSrc, Card320, WebP)
	if head := header(t, out); strings.Contains(head, "n-pages") {
		t.Errorf("the preview of a GIF is animated:\n%s", head)
	}
}

// hugePNG is a valid, completely white-less (all black) 1-bit PNG of any
// size. Its data compresses to almost nothing, so the file is small.
func hugePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		binary.Write(&buf, binary.BigEndian, uint32(len(data)))
		body := append([]byte(kind), data...)
		buf.Write(body)
		binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(body))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(height))
	ihdr[8], ihdr[9] = 1, 0 // 1 bit per pixel, greyscale
	chunk("IHDR", ihdr)
	var data bytes.Buffer
	z := zlib.NewWriter(&data)
	row := make([]byte, 1+(width+7)/8) // filter byte + packed pixels
	for y := 0; y < height; y++ {
		if _, err := z.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	chunk("IDAT", data.Bytes())
	chunk("IEND", nil)
	return buf.Bytes()
}

func TestWhatIsNotAPictureIsRefused(t *testing.T) {
	s := newService(t)
	cases := map[string][]byte{
		"text.jpg":      []byte("this is not a picture"),
		"empty.png":     {},
		"script.svg":    []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><script>alert(1)</script></svg>`),
		"truncated.jpg": jpegBytes(t, 400, 300)[:40],
		"archive.zip":   []byte("PK\x03\x04 and so on"),
		"too-wide.png":  hugePNG(t, MaxSide+1, 10),
		"too-high.png":  hugePNG(t, 10, MaxSide+1),
		"too-many.png":  hugePNG(t, 10001, 10000),
	}
	for name, data := range cases {
		_, err := s.Probe(ctx, write(t, name, data))
		if !errors.Is(err, ErrNotAnImage) {
			t.Errorf("%s: probe = %v, want ErrNotAnImage", name, err)
		}
	}
	if _, err := s.Probe(ctx, filepath.Join(t.TempDir(), "missing.jpg")); !errors.Is(err, ErrNotAnImage) {
		t.Errorf("missing file: %v", err)
	}
	// The limits themselves are fine: the refusals above are about size,
	// not about the way the samples are built.
	for name, size := range map[string][2]int{"widest.png": {MaxSide, 10}, "largest.png": {10000, 10000}} {
		info, err := s.Probe(ctx, write(t, name, hugePNG(t, size[0], size[1])))
		if err != nil || info.Width != size[0] || info.Height != size[1] {
			t.Errorf("%s: %+v, %v", name, info, err)
		}
	}
}

func TestBrokenPictureDataFailsWithoutLeftovers(t *testing.T) {
	s := newService(t)
	// The header is fine, the picture data is missing.
	data := jpegBytes(t, 1200, 800)
	path := write(t, "half.jpg", data[:len(data)/3])
	info, err := s.Probe(ctx, path)
	if err != nil {
		// Refused already at the header: also fine, as long as it is reported as such.
		if !errors.Is(err, ErrNotAnImage) {
			t.Errorf("probe of a truncated file = %v", err)
		}
		return
	}
	_, err = s.Rendition(ctx, Source{Key: keyA, Path: path, Info: info}, Card640, WebP)
	if err == nil {
		// libvips may salvage what is there; then the result must be whole.
		if w, h := sizeOf(t, s, Source{Key: keyA, Path: path, Info: info}, Card640, WebP); w != 640 || h != 400 {
			t.Errorf("salvaged preview is %dx%d", w, h)
		}
		return
	}
	entries, _ := os.ReadDir(s.keyDir(keyA))
	if len(entries) != 0 {
		t.Errorf("a failed conversion left %d files behind", len(entries))
	}
}

// ---- Cache -------------------------------------------------------------------

func TestRenditionsAreMadeOnce(t *testing.T) {
	s := newService(t)
	src := source(t, s, keyA, jpegFile(t, 1600, 1000))
	first, err := s.Rendition(ctx, src, Card640, WebP)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(first)

	// The second request is answered from the cache: it works even when
	// the original is gone.
	if err := os.Remove(src.Path); err != nil {
		t.Fatal(err)
	}
	second, err := s.Rendition(ctx, src, Card640, WebP)
	if err != nil || second != first {
		t.Fatalf("second request = %s, %v", second, err)
	}
	after, _ := os.Stat(second)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("the cached file was written again")
	}
	// What is not cached needs the original.
	if _, err := s.Rendition(ctx, src, Card320, WebP); err == nil {
		t.Error("a preview was made without its original")
	}
	if entries, _ := os.ReadDir(s.keyDir(keyA)); len(entries) != 1 {
		t.Errorf("%d files in the cache, want 1 (no temporary files)", len(entries))
	}
}

func TestConcurrentRequestsShareTheWork(t *testing.T) {
	s := newService(t)
	src := source(t, s, keyA, jpegFile(t, 1600, 1000))
	var wg sync.WaitGroup
	paths := make([]string, 12)
	errs := make([]error, 12)
	for i := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Three different previews, each asked for four times.
			paths[i], errs[i] = s.Rendition(ctx, src, CardVariants[i%3], AVIF)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if paths[i] != paths[i%3] {
			t.Errorf("request %d got %s, request %d got %s", i, paths[i], i%3, paths[i%3])
		}
	}
	if entries, _ := os.ReadDir(s.keyDir(keyA)); len(entries) != 3 {
		t.Errorf("%d files in the cache, want 3", len(entries))
	}
}

func TestWarmMakesEverything(t *testing.T) {
	s := newService(t)
	src := source(t, s, keyA, jpegFile(t, 800, 500))
	if err := s.Warm(ctx, src); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(s.keyDir(keyA))
	if len(entries) != len(Variants)*len(Formats) {
		t.Errorf("%d files after warming, want %d", len(entries), len(Variants)*len(Formats))
	}
}

func TestCleanupDropsPicturesNobodyNamesAnyMore(t *testing.T) {
	s := newService(t)
	path := jpegFile(t, 800, 500)
	for _, key := range []string{keyA, keyB} {
		if _, err := s.Rendition(ctx, source(t, s, key, path), Card320, WebP); err != nil {
			t.Fatal(err)
		}
	}
	// A stray file in the cache root is not a picture directory.
	if err := os.WriteFile(filepath.Join(s.dir, "note.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := s.Cleanup(ctx, func(key string) (bool, error) { return key == keyA, nil })
	if err != nil || removed != 1 {
		t.Fatalf("cleanup = %d, %v; want 1", removed, err)
	}
	if _, err := os.Stat(s.keyDir(keyA)); err != nil {
		t.Errorf("the kept picture is gone: %v", err)
	}
	if _, err := os.Stat(s.keyDir(keyB)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the dropped picture is still there: %v", err)
	}
	// A failing lookup stops the cleanup and removes nothing.
	failed := errors.New("database is away")
	if _, err := s.Cleanup(ctx, func(string) (bool, error) { return false, failed }); !errors.Is(err, failed) {
		t.Errorf("cleanup with a failing lookup = %v", err)
	}
	if _, err := os.Stat(s.keyDir(keyA)); err != nil {
		t.Errorf("a failed cleanup removed a picture: %v", err)
	}
	// An empty cache is fine.
	if removed, err := New(filepath.Join(t.TempDir(), "none")).Cleanup(ctx, func(string) (bool, error) { return false, nil }); err != nil || removed != 0 {
		t.Errorf("cleanup of a missing cache = %d, %v", removed, err)
	}
}

func TestKeysCannotLeaveTheCache(t *testing.T) {
	s := newService(t)
	path := jpegFile(t, 800, 500)
	for _, key := range []string{"", "short", "../../../../etc/passwd", "AA11AA11AA11AA11", "aa11aa11/../bb22bb22", "aa11aa11aa11aa1g", strings.Repeat("a", 129)} {
		if _, err := s.Rendition(ctx, Source{Key: key, Path: path, Info: Info{800, 500}}, Card320, WebP); err == nil {
			t.Errorf("key %q was accepted", key)
		}
		if err := s.Remove(key); err != nil {
			t.Errorf("Remove(%q) = %v", key, err)
		}
	}
	src := Source{Key: keyA, Path: path, Info: Info{800, 500}}
	if _, err := s.Rendition(ctx, src, Card320, Format("png")); err == nil {
		t.Error("an unknown format was accepted")
	}
	if _, err := s.Rendition(ctx, src, Variant{Name: "../x", Width: 10, Height: 10}, WebP); err == nil {
		t.Error("an unknown variant was accepted")
	}
	if entries, _ := os.ReadDir(filepath.Dir(s.dir)); len(entries) > 1 {
		t.Errorf("files appeared outside the cache: %v", entries)
	}
}

func TestCancelledRequestsStop(t *testing.T) {
	s := newService(t)
	src := source(t, s, keyA, jpegFile(t, 3000, 2000))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Rendition(cancelled, src, Card1280, AVIF); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled request = %v", err)
	}
	// A conversion that takes too long is stopped and leaves nothing.
	s.timeout = time.Millisecond
	if _, err := s.Rendition(ctx, src, Full1920, AVIF); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("request over the time limit = %v", err)
	}
	if entries, _ := os.ReadDir(s.keyDir(keyA)); len(entries) != 0 {
		t.Errorf("%d files left by stopped conversions", len(entries))
	}
}

func TestVariantNames(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range Variants {
		if seen[v.Name] {
			t.Errorf("variant name %q is used twice", v.Name)
		}
		seen[v.Name] = true
		got, ok := VariantByName(v.Name)
		if !ok || got != v {
			t.Errorf("VariantByName(%q) = %+v, %v", v.Name, got, ok)
		}
		if v.Card && v.Width*10 != v.Height*16 {
			t.Errorf("card variant %s is %dx%d, not 16:10", v.Name, v.Width, v.Height)
		}
	}
	if _, ok := VariantByName("card-9999"); ok {
		t.Error("an unknown name was found")
	}
	if len(CardVariants)+len(FullVariants) != len(Variants) {
		t.Error("CardVariants and FullVariants do not cover Variants")
	}
}

// Pages announce the size of a preview before it exists; the numbers must
// be the ones libvips produces.
func TestAnnouncedSizesMatchTheFiles(t *testing.T) {
	s := newService(t)
	shapes := []struct {
		name          string
		width, height int
	}{
		{"landscape", 3000, 2000},
		{"wide banner", 2400, 600},
		{"square", 1500, 1500},
		{"portrait", 1200, 1800},
		{"small", 400, 250},
		{"small and odd", 333, 211},
		{"low banner", 1000, 150},
		{"between the sizes", 1000, 700},
	}
	for i, shape := range shapes {
		key := strings.Repeat(string("0123456789abcdef"[i]), 16)
		src := source(t, s, key, jpegFile(t, shape.width, shape.height))
		for _, v := range Variants {
			gotW, gotH := sizeOf(t, s, src, v, WebP)
			wantW, wantH := v.Size(src.Info)
			// libvips rounds the shorter side of a scaled picture in its
			// own way; one pixel is not worth a layout shift.
			if abs(gotW-wantW) > 1 || abs(gotH-wantH) > 1 {
				t.Errorf("%s (%dx%d) as %s: file is %dx%d, announced %dx%d",
					shape.name, shape.width, shape.height, v.Name, gotW, gotH, wantW, wantH)
			}
		}
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func TestSizeOfAnUnknownPictureIsTheBox(t *testing.T) {
	if w, h := Card640.Size(Info{}); w != 640 || h != 400 {
		t.Errorf("size without measurements = %dx%d, want the box 640x400", w, h)
	}
}

func TestParseFormat(t *testing.T) {
	for _, ending := range []string{"avif", "webp"} {
		if f, ok := ParseFormat(ending); !ok || string(f) != ending {
			t.Errorf("ParseFormat(%q) = %q, %v", ending, f, ok)
		}
	}
	for _, ending := range []string{"", "jpg", "AVIF", "webp/..", "png"} {
		if _, ok := ParseFormat(ending); ok {
			t.Errorf("ParseFormat(%q) was accepted", ending)
		}
	}
}
