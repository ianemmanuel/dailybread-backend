package images

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // decodes PNG

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decodes WebP
)

const (
	maxEdge   = 1600
	maxPixels = 40_000_000
	quality   = 85
	blurEdge  = 16
)

// master is the public form of a photo.
type master struct {
	jpeg          []byte
	width, height int
	blur          string
	source        string // the content type of what was uploaded, as decoded
}

// transform makes the master of a photo: turned the way it was taken, on white,
// at least its shape's edge on the shorter side and at most maxEdge long, as a JPEG with nothing of the original but its pixels.
// Its header is read first, so a file that claims to be enormous is never decoded.
func transform(b []byte, as Shape) (master, error) {
	head, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return master{}, errKind
	}
	switch short := min(head.Width, head.Height); {
	case head.Width*head.Height > maxPixels:
		return master{}, bad("IMAGE_TOO_LARGE", "That photo has too many pixels. The most is 40 megapixels.")
	case short < as.minEdge:
		return master{}, bad("IMAGE_TOO_SMALL", fmt.Sprintf("That photo is too small. Its shorter side must be at least %d pixels.", as.minEdge))
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return master{}, errKind
	}
	edge, from := maxEdge, src.Bounds()
	if as.square > 0 {
		edge, from = as.square, middle(from)
	}
	out := orient(fit(src, from, edge), orientation(format, b))
	var full, small bytes.Buffer
	if err := jpeg.Encode(&full, out, &jpeg.Options{Quality: quality}); err != nil {
		return master{}, err
	}
	if err := jpeg.Encode(&small, fit(out, out.Bounds(), blurEdge), &jpeg.Options{Quality: 60}); err != nil {
		return master{}, err
	}
	return master{jpeg: full.Bytes(), width: out.Bounds().Dx(), height: out.Bounds().Dy(), source: "image/" + format,
		blur: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(small.Bytes())}, nil
}

// middle is the largest square in the centre of b.
func middle(b image.Rectangle) image.Rectangle {
	n := min(b.Dx(), b.Dy())
	at := image.Pt(b.Min.X+(b.Dx()-n)/2, b.Min.Y+(b.Dy()-n)/2)
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(n, n))}
}

// fit scales what is inside b of src down to at most edge on its longer side, on
// white.
func fit(src image.Image, b image.Rectangle, edge int) *image.RGBA {
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > edge {
		w, h = max(1, (w*edge+long/2)/long), max(1, (h*edge+long/2)/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

// orient turns an image the way EXIF orientation o (1-8) says it was taken.
func orient(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if o >= 5 {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			var tx, ty int
			switch o {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			dst.SetRGBA(tx, ty, src.RGBAAt(x, y))
		}
	}
	return dst
}

// orientation reads the EXIF orientation of a JPEG or a WebP; 1 when it has none.
func orientation(format string, b []byte) int {
	switch format {
	case "jpeg":
		for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
			kind, size := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
			if kind == 0xDA || size < 2 || i+2+size > len(b) {
				return 1
			}
			if body := b[i+4 : i+2+size]; kind == 0xE1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
				return tiffOrientation(body[6:])
			}
			i += 2 + size
		}
	case "webp":
		for i := 12; i+8 <= len(b); {
			size := int(binary.LittleEndian.Uint32(b[i+4:]))
			if size > len(b)-i-8 {
				return 1
			}
			if string(b[i:i+4]) == "EXIF" {
				return tiffOrientation(bytes.TrimPrefix(b[i+8:i+8+size], []byte("Exif\x00\x00")))
			}
			i += 8 + size + size%2
		}
	}
	return 1
}

// tiffOrientation finds tag 0x0112 in the first directory of a TIFF header.
func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	at := int64(order.Uint32(b[4:]))
	if at+2 > int64(len(b)) {
		return 1
	}
	for i, n := at+2, int(order.Uint16(b[at:])); n > 0 && i+12 <= int64(len(b)); i, n = i+12, n-1 {
		if order.Uint16(b[i:]) == 0x0112 {
			return int(order.Uint16(b[i+8:]))
		}
	}
	return 1
}
