package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// photo is a JPEG of w×h whose stored left quarter is red and the rest blue,
// tagged with an EXIF orientation unless turn is 0.
func photo(t *testing.T, w, h, turn int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/4 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	if turn == 0 {
		return b.Bytes()
	}
	// A big-endian TIFF block with one IFD entry: orientation, a SHORT.
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint16(tiff[18:], uint16(turn))
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{}, b.Bytes()[:2]...)
	out = append(out, app1...)
	out = append(out, seg...)
	return append(out, b.Bytes()[2:]...)
}

func decoded(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r > 0xa000 && g < 0x6000 && b < 0x6000
}

func TestOrientationIsRead(t *testing.T) {
	for turn := 1; turn <= 8; turn++ {
		if got := orientation(photo(t, 40, 20, turn)); got != turn {
			t.Errorf("orientation %d read as %d", turn, got)
		}
	}
	if got := orientation(photo(t, 40, 20, 0)); got != 1 {
		t.Errorf("no EXIF read as %d", got)
	}
	if got := orientation([]byte("GIF89a")); got != 1 {
		t.Errorf("not a JPEG read as %d", got)
	}
}

func TestRotateTurnsTheStoredPixels(t *testing.T) {
	// Orientation 6 is shown turned a quarter clockwise: the stored left edge
	// becomes the top.
	img := decoded(t, photo(t, 80, 40, 0))
	src := image.NewRGBA(img.Bounds())
	for y := range 40 {
		for x := range 80 {
			src.Set(x, y, img.At(x, y))
		}
	}
	out := rotate(src, 6)
	if b := out.Bounds(); b.Dx() != 40 || b.Dy() != 80 {
		t.Fatalf("turned to %v", b)
	}
	if !isRed(out.At(20, 2)) || isRed(out.At(20, 78)) {
		t.Error("the stored left edge is not at the top")
	}
}

func TestThumbnailKeepsTheTopAsShown(t *testing.T) {
	// Stored 2000×500, shown 500×2000: a tall strip whose shown top is the
	// stored left edge, the red one.
	b, err := thumbnail(photo(t, 2000, 500, 6))
	if err != nil {
		t.Fatal(err)
	}
	img := decoded(t, b)
	if r := img.Bounds(); r.Dx() != 360 || r.Dy() != 720 {
		t.Fatalf("thumbnail is %v, want 360×720", r)
	}
	if !isRed(img.At(180, 20)) {
		t.Error("the top of the thumbnail is not the top of the picture")
	}

	// Upright, the same strip keeps its stored top.
	b, err = thumbnail(photo(t, 500, 2000, 1))
	if err != nil {
		t.Fatal(err)
	}
	if r := decoded(t, b).Bounds(); r.Dx() != 360 || r.Dy() != 720 {
		t.Fatalf("upright thumbnail is %v", r)
	}
}

func TestCrop(t *testing.T) {
	cases := []struct {
		w, h, turn int
		want       image.Rectangle
	}{
		{100, 100, 1, image.Rect(0, 0, 100, 100)},   // square: all of it
		{100, 500, 1, image.Rect(0, 0, 100, 200)},   // tall: the top
		{100, 500, 3, image.Rect(0, 300, 100, 500)}, // upside down: the stored bottom
		{500, 100, 6, image.Rect(0, 0, 200, 100)},   // shown tall, top stored left
		{500, 100, 8, image.Rect(300, 0, 500, 100)}, // shown tall, top stored right
		{500, 100, 1, image.Rect(150, 0, 350, 100)}, // wide: the middle
		{100, 500, 6, image.Rect(0, 150, 100, 350)}, // shown wide: the stored middle
	}
	for _, c := range cases {
		if got := crop(image.Rect(0, 0, c.w, c.h), c.turn); got != c.want {
			t.Errorf("%dx%d turned %d: %v, want %v", c.w, c.h, c.turn, got, c.want)
		}
	}
}

func TestPreviewLeavesTransparencyAlone(t *testing.T) {
	transparent := image.NewNRGBA(image.Rect(0, 0, 3000, 3000))
	var b bytes.Buffer
	if err := png.Encode(&b, transparent); err != nil {
		t.Fatal(err)
	}
	if out, err := preview(b.Bytes()); err != nil || out != nil {
		t.Errorf("transparency would be lost: %d bytes, %v", len(out), err)
	}
}
