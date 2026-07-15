package imaging

import (
	"image"

	"github.com/buckket/go-blurhash"
)

// ComputeBlurhash computes a blurhash string for the given image.
func ComputeBlurhash(img image.Image) (string, error) {
	return blurhash.Encode(4, 3, img)
}
