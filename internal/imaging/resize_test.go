package imaging

import (
	"image"
	"image/color"
	"os"
	"testing"
)

func TestGenerateDerivatives(t *testing.T) {
	// Create a 1200x800 RGBA image filled with a solid color.
	img := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	fill := color.RGBA{R: 100, G: 150, B: 200, A: 255}
	for y := 0; y < 800; y++ {
		for x := 0; x < 1200; x++ {
			img.SetRGBA(x, y, fill)
		}
	}

	tmpDir := t.TempDir()
	d, err := GenerateDerivatives(img, tmpDir, "test")
	if err != nil {
		t.Fatalf("GenerateDerivatives returned error: %v", err)
	}

	for _, path := range []string{d.ThumbPath, d.MediumPath, d.FullPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("file not found: %s: %v", path, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("file is empty: %s", path)
		}
	}
}
