package images

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
)

// photo is w×h: red on its left half, green on its right.
func photo(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{220, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 200, 0, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	return m
}

func asJPEG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func asPNG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// taken puts an EXIF orientation, and a place, into a JPEG.
func taken(j []byte, o uint16) []byte {
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, byte(o >> 8), byte(o), 0, 0, 0, 0, 0, 0}
	body := append([]byte("Exif\x00\x00"), tiff...)
	body = append(body, "GPS -1.28 36.82"...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(body)+2)) //nolint:gosec // a few bytes
	return slices.Concat(j[:2], seg, body, j[2:])
}

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestTransform(t *testing.T) {
	m, err := transform(asJPEG(t, photo(2000, 1000)), Item)
	if err != nil || m.width != 1600 || m.height != 800 || m.source != "image/jpeg" {
		t.Fatalf("%dx%d %s %v", m.width, m.height, m.source, err)
	}
	if small, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(strings.TrimPrefix(m.blur, "data:image/jpeg;base64,")))); err != nil || small.Width != 16 {
		t.Errorf("blur: %+v %v", small, err)
	}
	// A small enough photo is not enlarged; a clear one is laid on white.
	clearPNG := image.NewNRGBA(image.Rect(0, 0, 700, 600))
	if m, err = transform(asPNG(t, clearPNG), Item); err != nil || m.width != 700 || m.source != "image/png" {
		t.Fatalf("%d %s %v", m.width, m.source, err)
	}
	got, _, _ := image.Decode(bytes.NewReader(m.jpeg))
	if r, g, b, _ := got.At(300, 300).RGBA(); r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Error("transparency is not white")
	}
	huge := asPNG(t, photo(700, 700))
	binary.BigEndian.PutUint32(huge[16:], 60_000) // a header that lies about its size…
	binary.BigEndian.PutUint32(huge[20:], 60_000)
	for name, c := range map[string]struct {
		b    []byte
		want string
	}{
		"too small":    {asJPEG(t, photo(2000, 599)), "IMAGE_TOO_SMALL"},
		"no photo":     {[]byte("<svg onload=alert(1)>"), "UNSUPPORTED_MEDIA_TYPE"},
		"cut short":    {asPNG(t, photo(700, 700))[:200], "UNSUPPORTED_MEDIA_TYPE"},
		"a lying file": {huge, "UNSUPPORTED_MEDIA_TYPE"}, // …fails its checksum before anything is decoded
	} {
		if _, err := transform(c.b, Item); code(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if m, err := transform(asPNG(t, photo(300, 256)), Menu); err != nil || m.height != 256 {
		t.Errorf("a menu's small logo: %+v, %v", m, err)
	}
	// A cuisine's is its middle, square and small.
	wide := image.NewRGBA(image.Rect(0, 0, 1800, 900))
	draw.Draw(wide, wide.Bounds(), image.NewUniform(color.RGBA{0, 0, 200, 255}), image.Point{}, draw.Src)
	draw.Draw(wide, image.Rect(450, 0, 1350, 900), image.NewUniform(color.RGBA{200, 0, 0, 255}), image.Point{}, draw.Src)
	if m, err = transform(asPNG(t, wide), Cuisine); err != nil || m.width != 512 || m.height != 512 {
		t.Fatalf("a cuisine: %dx%d %v", m.width, m.height, err)
	}
	got, _, _ = image.Decode(bytes.NewReader(m.jpeg))
	for _, x := range []int{8, 256, 504} {
		if r, _, b, _ := got.At(x, 256).RGBA(); r < b {
			t.Errorf("not the middle at %d", x)
		}
	}
	if _, err := transform(asPNG(t, photo(1000, 899)), Cuisine); code(err) != "IMAGE_TOO_SMALL" {
		t.Errorf("a small cuisine: %v", err)
	}
	if _, err := transform(asPNG(t, image.NewGray(image.Rect(0, 0, 8000, 5001))), Item); code(err) != "IMAGE_TOO_LARGE" {
		t.Errorf("40 megapixels: %v", err)
	}
}

// Turned as it was taken, and nothing of the camera's notes left.
func TestOrientation(t *testing.T) {
	j := asJPEG(t, photo(1200, 800))
	red := func(m master, x, y int) bool {
		i, _, err := image.Decode(bytes.NewReader(m.jpeg))
		if err != nil {
			t.Fatal(err)
		}
		r, g, _, _ := i.At(x, y).RGBA()
		return r > g
	}
	for o, want := range map[uint16]struct {
		w, h   int
		x, y   int // a point that must be red
		nx, ny int // and one that must not
	}{
		1: {1200, 800, 10, 10, 1190, 10}, 2: {1200, 800, 1190, 10, 10, 10}, 3: {1200, 800, 1190, 10, 10, 10}, 4: {1200, 800, 10, 10, 1190, 10},
		5: {800, 1200, 10, 10, 10, 1190}, 6: {800, 1200, 10, 10, 10, 1190}, 7: {800, 1200, 10, 1190, 10, 10}, 8: {800, 1200, 10, 1190, 10, 10},
	} {
		m, err := transform(taken(j, o), Item)
		if err != nil || m.width != want.w || m.height != want.h || !red(m, want.x, want.y) || red(m, want.nx, want.ny) {
			t.Errorf("orientation %d: %dx%d %v", o, m.width, m.height, err)
		}
		if bytes.Contains(m.jpeg, []byte("GPS")) || bytes.Contains(m.jpeg, []byte("Exif")) {
			t.Errorf("orientation %d: the camera's notes were published", o)
		}
	}
	for _, b := range [][]byte{nil, []byte("RIFF"), {0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, []byte("RIFF\x00\x00\x00\x00WEBPEXIF\xff\xff\xff\xff")} {
		if orientation("jpeg", b) != 1 || orientation("webp", b) != 1 {
			t.Error("a broken header")
		}
	}
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0}
	if got := orientation("webp", slices.Concat([]byte("RIFF\x00\x00\x00\x00WEBPEXIF"), []byte{byte(len(tiff)), 0, 0, 0}, tiff)); got != 6 {
		t.Errorf("webp: %d", got)
	}
}

// shelf is both buckets in memory.
type shelf struct {
	files map[string][]byte
	fail  string // a key prefix whose Put or Copy fails
}

func (s *shelf) Enabled() bool         { return true }
func (s *shelf) URL(key string) string { return "https://media.example/" + key }
func (s *shelf) PresignPutSized(_ context.Context, key, _ string, _ int64) (string, error) {
	return "https://put.example/" + key, nil
}
func (s *shelf) Head(_ context.Context, key string) (objectstore.Object, error) {
	b, ok := s.files[key]
	if !ok {
		return objectstore.Object{}, objectstore.ErrObjectNotFound
	}
	return objectstore.Object{Size: int64(len(b)), ETag: "e"}, nil
}
func (s *shelf) Get(_ context.Context, key, _ string, _ int64) ([]byte, error) {
	return s.files[key], nil
}
func (s *shelf) CopyIfMatch(_ context.Context, from, _, to, _ string) (string, error) {
	if s.fail != "" && strings.HasPrefix(to, s.fail) {
		return "", errors.New("storage is down")
	}
	s.files[to] = s.files[from]
	return "e", nil
}
func (s *shelf) Put(_ context.Context, key, _ string, b []byte) error { s.files[key] = b; return nil }
func (s *shelf) Delete(_ context.Context, key string) error           { delete(s.files, key); return nil }

func TestPublish(t *testing.T) {
	ctx := context.Background()
	private, public := &shelf{files: map[string][]byte{}}, &shelf{files: map[string][]byte{}}
	s := New()
	if _, _, err := s.Stage(ctx, "m1", "image/jpeg", 10); code(err) != "STORAGE_NOT_CONFIGURED" {
		t.Error(err)
	}
	s.Private, s.Public = private, public
	for want, ask := range map[string]struct {
		kind string
		size int64
	}{"UNSUPPORTED_MEDIA_TYPE": {"image/svg+xml", 10}, "EMPTY_FILE": {"image/png", 0}, "FILE_TOO_LARGE": {"image/png", maxBytes + 1}} {
		if _, _, err := s.Stage(ctx, "m1", ask.kind, ask.size); code(err) != want {
			t.Errorf("%s: %v", want, err)
		}
	}
	put := func(b []byte) string {
		id, _, err := s.Stage(ctx, "m1", "image/jpeg", int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		private.files[staged("m1", id)] = b
		return id
	}
	good := asJPEG(t, photo(800, 600))
	a, b := put(good), put(good)
	ps, err := s.Publish(ctx, "m1", []string{a, b}, Item)
	if err != nil || len(ps) != 2 || ps[0].UploadID != a || !strings.HasPrefix(ps[0].OriginalKey, "meal-images/m1/") || len(public.files) != 2 || len(private.files) != 4 {
		t.Fatalf("%+v %v", ps, err)
	}
	s.Withdraw(ctx, ps)
	if len(public.files) != 0 || len(private.files) != 2 {
		t.Errorf("left behind: %d public, %d private", len(public.files), len(private.files))
	}
	// Another merchant's upload, a made-up one and a bad one publish nothing, and
	// take what went before with them.
	small := put(asJPEG(t, photo(800, 100)))
	for want, ask := range map[string][]string{"UPLOAD_NOT_FOUND": {a, "../../m1/" + b}, "IMAGE_TOO_SMALL": {a, small}} {
		if _, err := s.Publish(ctx, "m1", ask, Item); code(err) != want || len(public.files) != 0 {
			t.Errorf("%s: %v, %d public", want, err, len(public.files))
		}
	}
	if _, ok := private.files[staged("m1", small)]; ok {
		t.Error("a refused upload was kept")
	}
	if _, err := s.Publish(ctx, "m2", []string{a}, Item); code(err) != "UPLOAD_NOT_FOUND" {
		t.Errorf("another merchant's upload: %v", err)
	}
	private.fail = "meal-images/"
	if _, err := s.Publish(ctx, "m1", []string{a}, Item); err == nil || len(public.files) != 0 {
		t.Errorf("no original, yet public: %v", err)
	}
	s.Unstage(ctx, "m2", a)
	if _, ok := private.files[staged("m1", a)]; !ok {
		t.Error("another merchant dropped it")
	}
	s.Unstage(ctx, "m1", a, b)
	if len(private.files) != 0 {
		t.Error("not dropped")
	}
}
