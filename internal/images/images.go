// Package images turns uploaded pictures into preview images: several sizes
// as AVIF and WebP, cropped to 16:10 for cards, without EXIF or other
// metadata.
//
// The work is done by the libvips command line in a short-lived child
// process (see docs/decisions.md D-5): picture data never sits in the
// server's memory, and a broken file cannot take the server down. Results
// are files in a cache directory that can be thrown away and rebuilt from
// the originals at any time. Video and audio files are never touched.
package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Format is an output format of preview images.
type Format string

// Both formats are produced for every picture: AVIF is smaller, WebP is
// understood by every browser still in use.
const (
	AVIF Format = "avif"
	WebP Format = "webp"
)

// Formats lists the output formats, the preferred one first.
var Formats = []Format{AVIF, WebP}

// ContentType returns the media type of the format.
func (f Format) ContentType() string { return "image/" + string(f) }

// valid reports whether f is one of Formats.
func (f Format) valid() bool { return f == AVIF || f == WebP }

// ParseFormat reads a format from the ending of a file name ("avif").
func ParseFormat(ending string) (Format, bool) {
	f := Format(ending)
	return f, f.valid()
}

// saveOptions are the libvips save options: lossy at a quality where
// compression is hard to spot at preview size, and no metadata at all.
func (f Format) saveOptions() string {
	if f == AVIF {
		return "[Q=52,effort=4,keep=none]"
	}
	return "[Q=78,keep=none]"
}

// Variant is one size of a preview image. The picture is scaled down to
// fit Width×Height and never scaled up.
type Variant struct {
	// Name is part of file names and addresses.
	Name          string
	Width, Height int
	// Card variants are cut to the 16:10 box, around the most interesting
	// part of the picture. Pictures that are far from that shape are left
	// whole instead (see Whole). Without Card the picture always stays whole.
	Card bool
}

// The sizes: cards and thumbnails in 16:10 (320 for lists, 640 for the grid
// and high-density lists, 960 and 1280 for pinned cards and high-density
// screens), and whole pictures for the gallery.
var (
	Card320  = Variant{Name: "card-320", Width: 320, Height: 200, Card: true}
	Card640  = Variant{Name: "card-640", Width: 640, Height: 400, Card: true}
	Card960  = Variant{Name: "card-960", Width: 960, Height: 600, Card: true}
	Card1280 = Variant{Name: "card-1280", Width: 1280, Height: 800, Card: true}
	Full960  = Variant{Name: "full-960", Width: 960, Height: 960}
	Full1920 = Variant{Name: "full-1920", Width: 1920, Height: 1920}
)

// Variants lists every size that is produced.
var Variants = []Variant{Card320, Card640, Card960, Card1280, Full960, Full1920}

// CardVariants and FullVariants are the sizes of each kind, smallest first.
var (
	CardVariants = []Variant{Card320, Card640, Card960, Card1280}
	FullVariants = []Variant{Full960, Full1920}
)

// VariantByName finds a variant by its name.
func VariantByName(name string) (Variant, bool) {
	for _, v := range Variants {
		if v.Name == name {
			return v, true
		}
	}
	return Variant{}, false
}

// Limits for source pictures. They keep a single conversion short and its
// memory small; a picture beyond them is refused, not shrunk.
const (
	MaxSide   = 20000       // pixels per side
	MaxPixels = 100_000_000 // pixels in total (100 megapixels)
)

// Extensions are the file endings accepted for pictures. libvips decides
// by content what a file really is; the list is what the form offers.
var Extensions = []string{"jpg", "jpeg", "png", "webp", "gif", "avif"}

var (
	// ErrNotAnImage means libvips cannot read the file as a picture, or
	// the picture is larger than MaxSide/MaxPixels.
	ErrNotAnImage = errors.New("images: not a picture that can be read")
	// ErrUnavailable means the libvips command line is not installed.
	ErrUnavailable = errors.New("images: the libvips command line (vips) is not installed")
)

// Info describes a source picture as it is shown: Width and Height are
// measured after turning the picture upright (EXIF orientation).
type Info struct {
	Width, Height int
}

// Whole reports whether card variants leave a picture of this shape whole
// instead of cutting it to 16:10. That is the case for everything narrower
// than 4:3 (square covers, portrait posters): cutting those to 16:10 would
// lose more than a third of the picture. Pages show them inside the 16:10
// box with space at the sides.
func Whole(width, height int) bool {
	return width*3 < height*4
}

// Size returns how large the preview of a picture is in this variant,
// so pages can announce it before the file exists. Pictures are never
// enlarged: one that is smaller than the box keeps its size (and is only
// cut where it sticks out of a card).
func (v Variant) Size(info Info) (width, height int) {
	if info.Width <= 0 || info.Height <= 0 {
		return v.Width, v.Height
	}
	if v.Card && !Whole(info.Width, info.Height) {
		// Scaled until it covers the box, then cut to it.
		if info.Width >= v.Width && info.Height >= v.Height {
			return v.Width, v.Height
		}
		return min(info.Width, v.Width), min(info.Height, v.Height)
	}
	// Scaled until it fits into the box.
	if info.Width <= v.Width && info.Height <= v.Height {
		return info.Width, info.Height
	}
	if info.Width*v.Height >= info.Height*v.Width { // the width decides
		return v.Width, max(1, roundDiv(info.Height*v.Width, info.Width))
	}
	return max(1, roundDiv(info.Width*v.Height, info.Height)), v.Height
}

// roundDiv divides two positive numbers and rounds to the nearest whole.
func roundDiv(a, b int) int { return (2*a + b) / (2 * b) }

// Source is a picture to make previews of.
type Source struct {
	// Key names the picture in the cache: the hash of its content.
	Key string
	// Path is the file to read.
	Path string
	Info
}

// Service makes and caches preview images.
type Service struct {
	dir     string // cache root
	timeout time.Duration

	// slots limits how many conversions run at once: each is a process
	// that uses a CPU core and some tens of megabytes for a moment.
	slots chan struct{}

	// making guards output files while they are written, so two requests
	// for the same preview make it once. Locks are shared by hash of the
	// file name: a fixed number, however many pictures there are.
	making [64]sync.Mutex

	mu      sync.Mutex
	vips    string // path of the vips binary, "" until found
	header  string // path of vipsheader
	looked  bool
	lookErr error
}

// Concurrency is how many pictures are converted at the same time.
const Concurrency = 2

// New returns a Service that keeps its results below cacheDir.
func New(cacheDir string) *Service {
	return &Service{
		dir: cacheDir, timeout: 2 * time.Minute,
		slots: make(chan struct{}, Concurrency),
	}
}

// Available reports whether the libvips tools are installed (ErrUnavailable
// if not).
func (s *Service) Available() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.looked {
		s.looked = true
		var err error
		if s.vips, err = exec.LookPath("vips"); err != nil {
			s.lookErr = ErrUnavailable
		} else if s.header, err = exec.LookPath("vipsheader"); err != nil {
			s.lookErr = ErrUnavailable
		}
	}
	return s.lookErr
}

// run starts a libvips tool with a clean environment and waits for it.
// Loaders that libvips itself marks as unsafe for untrusted files are
// switched off.
func (s *Service) run(ctx context.Context, binary string, args ...string) ([]byte, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "LD_LIBRARY_PATH=" + os.Getenv("LD_LIBRARY_PATH"),
		"TMPDIR=" + s.dir, "VIPS_BLOCK_UNTRUSTED=1", "VIPS_CONCURRENCY=2", "VIPS_WARNING=0",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(binary), ctx.Err())
		}
		message := strings.TrimSpace(stderr.String())
		if len(message) > 300 {
			message = message[:300]
		}
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(binary), err, message)
	}
	return stdout.Bytes(), nil
}

// Probe reads the size of a picture file. A file libvips cannot read, or a
// picture beyond the limits, is reported as ErrNotAnImage.
func (s *Service) Probe(ctx context.Context, path string) (Info, error) {
	if err := s.Available(); err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return Info{}, fmt.Errorf("create image cache: %w", err)
	}
	out, err := s.run(ctx, s.header, "-a", path)
	if err != nil {
		if ctx.Err() != nil {
			return Info{}, err
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return Info{}, fmt.Errorf("%w: %v", ErrNotAnImage, err)
		}
		return Info{}, err
	}
	fields := headerFields(out)
	info := Info{Width: fields["width"], Height: fields["height"]}
	// Orientations 5 to 8 lie on their side: shown upright, width and
	// height swap.
	if o := fields["orientation"]; o >= 5 && o <= 8 {
		info.Width, info.Height = info.Height, info.Width
	}
	if info.Width <= 0 || info.Height <= 0 || info.Width > MaxSide || info.Height > MaxSide ||
		int64(info.Width)*int64(info.Height) > MaxPixels {
		return Info{}, fmt.Errorf("%w: %d×%d pixels", ErrNotAnImage, info.Width, info.Height)
	}
	return info, nil
}

// headerFields picks the numeric fields out of "name: value" lines.
func headerFields(out []byte) map[string]int {
	fields := map[string]int{}
	for _, line := range strings.Split(string(out), "\n") {
		name, value, found := strings.Cut(line, ": ")
		if !found {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			fields[name] = n
		}
	}
	return fields
}

// validKey accepts the names used for cached pictures: lower-case hex
// (content hashes), so a key can never leave the cache directory.
func validKey(key string) bool {
	if len(key) < 8 || len(key) > 128 {
		return false
	}
	for _, r := range key {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (s *Service) keyDir(key string) string {
	return filepath.Join(s.dir, key[:2], key)
}

// lockFor returns the lock that guards one output file.
func (s *Service) lockFor(path string) *sync.Mutex {
	h := fnv.New32a()
	h.Write([]byte(path))
	return &s.making[h.Sum32()%uint32(len(s.making))]
}

// Rendition returns the file of one preview of a picture, making it first
// when the cache does not have it yet.
func (s *Service) Rendition(ctx context.Context, src Source, v Variant, f Format) (string, error) {
	if !validKey(src.Key) || !f.valid() {
		return "", fmt.Errorf("images: invalid key %q or format %q", src.Key, f)
	}
	if _, known := VariantByName(v.Name); !known {
		return "", fmt.Errorf("images: unknown variant %q", v.Name)
	}
	target := filepath.Join(s.keyDir(src.Key), v.Name+"."+string(f))
	if _, err := os.Stat(target); err == nil {
		return target, nil
	}
	if err := s.Available(); err != nil {
		return "", err
	}
	lock := s.lockFor(target)
	lock.Lock()
	defer lock.Unlock()
	if _, err := os.Stat(target); err == nil {
		return target, nil // made while we waited
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return "", fmt.Errorf("create image cache: %w", err)
	}
	// libvips picks the format by the ending, so the temporary name keeps it.
	tmp := filepath.Join(filepath.Dir(target), ".tmp-"+v.Name+"."+string(f))
	defer os.Remove(tmp)

	args := []string{"thumbnail", src.Path, tmp + f.saveOptions(), strconv.Itoa(v.Width),
		"--height", strconv.Itoa(v.Height), "--size", "down", "--export-profile", "srgb"}
	if v.Card && !Whole(src.Width, src.Height) {
		args = append(args, "--crop", "attention")
	}
	if _, err := s.run(ctx, s.vips, args...); err != nil {
		return "", fmt.Errorf("make %s.%s: %w", v.Name, f, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return "", fmt.Errorf("store preview image: %w", err)
	}
	return target, nil
}

// Warm makes every preview of a picture that is not cached yet. It stops
// at the first failure.
func (s *Service) Warm(ctx context.Context, src Source) error {
	for _, v := range Variants {
		for _, f := range Formats {
			if _, err := s.Rendition(ctx, src, v, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// Remove deletes the cached previews of a picture.
func (s *Service) Remove(key string) error {
	if !validKey(key) {
		return nil
	}
	if err := os.RemoveAll(s.keyDir(key)); err != nil {
		return fmt.Errorf("remove preview images: %w", err)
	}
	return nil
}

// Cleanup deletes the cached previews of every picture that keep does not
// name any more, and reports how many pictures were dropped. Previews are
// only a cache: dropping too many costs time, never data.
func (s *Service) Cleanup(ctx context.Context, keep func(key string) (bool, error)) (int, error) {
	shards, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read image cache: %w", err)
	}
	removed := 0
	for _, shard := range shards {
		if !shard.IsDir() {
			continue
		}
		keys, err := os.ReadDir(filepath.Join(s.dir, shard.Name()))
		if err != nil {
			return removed, fmt.Errorf("read image cache: %w", err)
		}
		for _, entry := range keys {
			if err := ctx.Err(); err != nil {
				return removed, err
			}
			key := entry.Name()
			if !entry.IsDir() || !validKey(key) {
				continue
			}
			wanted, err := keep(key)
			if err != nil {
				return removed, err
			}
			if wanted {
				continue
			}
			if err := s.Remove(key); err != nil {
				return removed, err
			}
			removed++
		}
	}
	return removed, nil
}
