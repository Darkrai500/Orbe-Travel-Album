package imaging

import (
	"fmt"
	"image"
	"os"
	"path/filepath"

	"github.com/chai2010/webp"
	xdraw "golang.org/x/image/draw"
)

// Derivatives holds paths to the generated WebP derivative images.
type Derivatives struct {
	ThumbPath  string
	MediumPath string
	FullPath   string
}

// scaleToFit scales src so that its longest dimension is at most maxPx.
// If src already fits within maxPx, it is returned unchanged.
func scaleToFit(src image.Image, maxPx int) image.Image {
	bounds := src.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	largest := w
	if h > largest {
		largest = h
	}
	if largest <= maxPx {
		return src
	}

	ratio := float64(maxPx) / float64(largest)
	newW := int(float64(w) * ratio)
	newH := int(float64(h) * ratio)

	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

// encodeWebP writes img to path as a lossy WebP file with the given quality.
func encodeWebP(img image.Image, path string, quality float32) error {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	defer f.Close()
	return webp.Encode(f, img, &webp.Options{Lossless: false, Quality: quality})
}

// GenerateDerivatives produces three WebP derivatives (thumb, medium, full)
// from img and writes them into dstDir, naming them with baseName as prefix.
func GenerateDerivatives(img image.Image, dstDir, baseName string) (Derivatives, error) {
	if err := os.MkdirAll(dstDir, 0750); err != nil {
		return Derivatives{}, fmt.Errorf("mkdir %s: %w", dstDir, err)
	}

	thumbPath := filepath.Join(dstDir, baseName+"_thumb.webp")
	mediumPath := filepath.Join(dstDir, baseName+"_medium.webp")
	fullPath := filepath.Join(dstDir, baseName+"_full.webp")

	thumb := scaleToFit(img, 400)
	if err := encodeWebP(thumb, thumbPath, 85); err != nil {
		return Derivatives{}, fmt.Errorf("encode thumb: %w", err)
	}

	medium := scaleToFit(img, 1200)
	if err := encodeWebP(medium, mediumPath, 85); err != nil {
		return Derivatives{}, fmt.Errorf("encode medium: %w", err)
	}

	full := scaleToFit(img, 4000)
	if err := encodeWebP(full, fullPath, 95); err != nil {
		return Derivatives{}, fmt.Errorf("encode full: %w", err)
	}

	return Derivatives{
		ThumbPath:  thumbPath,
		MediumPath: mediumPath,
		FullPath:   fullPath,
	}, nil
}
