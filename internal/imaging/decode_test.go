package imaging

import (
	"image"
	"image/color"
	"testing"
)

func TestIsHEIF(t *testing.T) {
	heic := append([]byte{0, 0, 0, 0x24}, []byte("ftypheic")...)
	mif1 := append([]byte{0, 0, 0, 0x18}, []byte("ftypmif1")...)
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0, 0, 0, 0, 0, 0, 0}
	cases := []struct {
		name string
		hdr  []byte
		want bool
	}{
		{"heic", heic, true},
		{"mif1", mif1, true},
		{"jpeg", jpeg, false},
		{"too short", []byte("ftyp"), false},
		{"ftyp wrong brand", append([]byte{0, 0, 0, 0x18}, []byte("ftypqt  ")...), false},
	}
	for _, c := range cases {
		if got := IsHEIF(c.hdr); got != c.want {
			t.Errorf("IsHEIF(%s) = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestDecodeImageHEIC decodes a real HEIC fixture (generated via macOS sips),
// proving the goheif/libde265 path works end to end.
func TestDecodeImageHEIC(t *testing.T) {
	img, err := DecodeImage("testdata/sample.heic")
	if err != nil {
		t.Fatalf("DecodeImage(heic): %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 48 || b.Dy() != 32 {
		t.Fatalf("heic bounds = %dx%d, want 48x32", b.Dx(), b.Dy())
	}
}

func TestApplyOrientation(t *testing.T) {
	// 2×2 image with four distinguishable pixels, keyed by their red channel:
	//   A B      A=10 B=20
	//   C D      C=30 D=40
	const A, B, C, D = 10, 20, 30, 40
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.Set(0, 0, color.RGBA{A, 0, 0, 255})
	src.Set(1, 0, color.RGBA{B, 0, 0, 255})
	src.Set(0, 1, color.RGBA{C, 0, 0, 255})
	src.Set(1, 1, color.RGBA{D, 0, 0, 255})

	// Expected red channels in row-major order [(0,0),(1,0),(0,1),(1,1)] for
	// each EXIF orientation (standard semantics).
	cases := map[int][4]uint8{
		1: {A, B, C, D}, // identity
		2: {B, A, D, C}, // mirror horizontal
		3: {D, C, B, A}, // rotate 180
		4: {C, D, A, B}, // mirror vertical
		5: {A, C, B, D}, // transpose (main diagonal)
		6: {C, A, D, B}, // rotate 90° CW
		7: {D, B, C, A}, // transverse (anti-diagonal)
		8: {B, D, A, C}, // rotate 90° CCW
	}

	red := func(img image.Image, x, y int) uint8 {
		r, _, _, _ := img.At(x, y).RGBA()
		return uint8(r >> 8)
	}

	for o, want := range cases {
		got := ApplyOrientation(src, o)
		if b := got.Bounds(); b.Dx() != 2 || b.Dy() != 2 {
			t.Errorf("orientation %d: bounds = %dx%d, want 2x2", o, b.Dx(), b.Dy())
			continue
		}
		have := [4]uint8{red(got, 0, 0), red(got, 1, 0), red(got, 0, 1), red(got, 1, 1)}
		if have != want {
			t.Errorf("orientation %d: pixels = %v, want %v", o, have, want)
		}
	}

	// Non-square check: orientation 6 must swap dimensions.
	wide := image.NewRGBA(image.Rect(0, 0, 4, 2))
	if b := ApplyOrientation(wide, 6).Bounds(); b.Dx() != 2 || b.Dy() != 4 {
		t.Errorf("orientation 6 on 4x2: bounds = %dx%d, want 2x4", b.Dx(), b.Dy())
	}
}
