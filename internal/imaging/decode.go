package imaging

import (
	"fmt"
	"image"
	"image/draw"
	"io"
	"os"

	// Standard-library decoders. HEIC/HEIF is handled separately via goheif
	// because the stdlib cannot decode it.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/jdeng/goheif"
)

// DecodeImage decodes the image at path. JPEG/PNG/GIF go through the standard
// library; HEIC/HEIF (e.g. iPhone photos) go through goheif.
func DecodeImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	head := make([]byte, 12)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek %q: %w", path, err)
	}

	if IsHEIF(head[:n]) {
		img, err := goheif.Decode(f)
		if err != nil {
			return nil, fmt.Errorf("heif decode %q: %w", path, err)
		}
		return img, nil
	}

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode %q: %w", path, err)
	}
	return img, nil
}

// IsHEIF reports whether header (the first bytes of a file) is a HEIF/HEIC
// container, detected via the ISO-BMFF "ftyp" box and a known brand.
func IsHEIF(header []byte) bool {
	if len(header) < 12 || string(header[4:8]) != "ftyp" {
		return false
	}
	switch string(header[8:12]) {
	case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1", "heif":
		return true
	}
	return false
}

// ApplyOrientation returns img rotated/flipped so that it displays upright,
// per the EXIF orientation value (1–8). Derivatives are written without EXIF,
// so the orientation must be baked into the pixels here. Orientation 1 (or any
// unknown value) returns img unchanged.
func ApplyOrientation(img image.Image, orientation int) image.Image {
	switch orientation {
	case 2:
		return flop(img)
	case 3:
		return rotate180(img)
	case 4:
		return flip(img)
	case 5:
		return flop(rotate90(img))
	case 6:
		return rotate90(img)
	case 7:
		return flop(rotate270(img))
	case 8:
		return rotate270(img)
	default:
		return img
	}
}

func toRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

// remap builds a dstW×dstH RGBA image, copying each source pixel (i,j) to the
// destination coordinate returned by m. It works on raw Pix (4-byte copies),
// avoiding the per-pixel color.Color boxing of image.At/Set — full-res photos
// run on the ingest hot path.
func remap(img image.Image, dstW, dstH int, m func(i, j int) (int, int)) *image.RGBA {
	src := toRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			di, dj := m(i, j)
			si := src.PixOffset(b.Min.X+i, b.Min.Y+j)
			do := dst.PixOffset(di, dj)
			copy(dst.Pix[do:do+4], src.Pix[si:si+4])
		}
	}
	return dst
}

func dims(img image.Image) (int, int) {
	b := img.Bounds()
	return b.Dx(), b.Dy()
}

// flop mirrors horizontally (left ↔ right).
func flop(img image.Image) image.Image {
	w, h := dims(img)
	return remap(img, w, h, func(i, j int) (int, int) { return w - 1 - i, j })
}

// flip mirrors vertically (top ↔ bottom).
func flip(img image.Image) image.Image {
	w, h := dims(img)
	return remap(img, w, h, func(i, j int) (int, int) { return i, h - 1 - j })
}

func rotate180(img image.Image) image.Image {
	w, h := dims(img)
	return remap(img, w, h, func(i, j int) (int, int) { return w - 1 - i, h - 1 - j })
}

// rotate90 rotates 90° clockwise.
func rotate90(img image.Image) image.Image {
	w, h := dims(img)
	return remap(img, h, w, func(i, j int) (int, int) { return h - 1 - j, i })
}

// rotate270 rotates 90° counter-clockwise.
func rotate270(img image.Image) image.Image {
	w, h := dims(img)
	return remap(img, h, w, func(i, j int) (int, int) { return j, w - 1 - i })
}
