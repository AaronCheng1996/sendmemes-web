package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// maxPixels refuses images that would take an unreasonable amount of memory
// to decode (four bytes a pixel).
const maxPixels = 80_000_000

var errTooManyPixels = errors.New("image too large to decode")

func decode(b []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > maxPixels {
		return nil, errTooManyPixels
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

// thumbnail makes a small JPEG for grids: short side 360, and never more than
// twice as long as wide, since a whole comic strip squeezed into a grid cell
// is a sliver of noise. Tall images keep their top, where the joke starts.
func thumbnail(b []byte) ([]byte, error) {
	img, err := decode(b)
	if err != nil {
		return nil, err
	}
	turn := orientation(b)
	r := img.Bounds()
	if w, h := r.Dx(), r.Dy(); h > 2*w {
		r.Max.Y = r.Min.Y + 2*w
	} else if w > 2*h {
		r.Min.X += (w - 2*h) / 2
		r.Max.X = r.Min.X + 2*h
	}
	scale := min(1, 360/float64(min(r.Dx(), r.Dy())))
	return encode(img, r, scale, turn, draw.BiLinear, 78)
}

// preview makes a JPEG sized for a phone screen. It declines (nil, nil) when
// the original is better left alone.
func preview(b []byte) ([]byte, error) {
	img, err := decode(b)
	if err != nil {
		return nil, err
	}
	if o, ok := img.(interface{ Opaque() bool }); ok && !o.Opaque() {
		return nil, nil // JPEG cannot carry the transparency
	}
	turn := orientation(b)
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	if turn >= 5 {
		w, h = h, w
	}
	// Limit the short side, so a long strip stays readable at full width.
	scale := min(1, 1440/float64(min(w, h)))
	if h <= 2*w {
		scale = min(scale, 2048/float64(max(w, h)))
	}
	out, err := encode(img, r, scale, turn, draw.CatmullRom, 84)
	if err != nil || len(out) >= len(b) {
		return nil, err
	}
	return out, nil
}

func encode(src image.Image, r image.Rectangle, scale float64, turn int, scaler draw.Scaler, quality int) ([]byte, error) {
	w, h := max(1, int(float64(r.Dx())*scale)), max(1, int(float64(r.Dy())*scale))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	scaler.Scale(dst, dst.Bounds(), src, r, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, rotate(dst, turn), &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// rotate applies an EXIF orientation (1-8).
func rotate(src *image.RGBA, turn int) *image.RGBA {
	if turn < 2 || turn > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if turn >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch turn {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dst.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(x, y):][:4])
		}
	}
	return dst
}

// orientation reads the EXIF orientation of a JPEG; 1 (upright) when it has
// none or cannot be read.
func orientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF && b[i+1] != 0xDA; {
		size := int(binary.BigEndian.Uint16(b[i+2:]))
		end := i + 2 + size
		if size < 2 || end > len(b) {
			return 1
		}
		if seg := b[i+4 : end]; b[i+1] == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i = end
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	off := int64(order.Uint32(t[4:]))
	if off+2 > int64(len(t)) {
		return 1
	}
	n := int64(order.Uint16(t[off:]))
	for i := range n {
		at := off + 2 + i*12
		if at+12 > int64(len(t)) {
			break
		}
		if order.Uint16(t[at:]) == 0x0112 {
			if v := int(order.Uint16(t[at+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}
