package imaging

import (
	"image"
	"image/color"
	"testing"
)

func TestComputeBlurhash(t *testing.T) {
	// Create a 100x100 RGBA image.
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	fill := color.RGBA{R: 200, G: 100, B: 50, A: 255}
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.SetRGBA(x, y, fill)
		}
	}

	result, err := ComputeBlurhash(img)
	if err != nil {
		t.Fatalf("ComputeBlurhash returned error: %v", err)
	}
	if result == "" {
		t.Fatal("ComputeBlurhash returned empty string")
	}
}
