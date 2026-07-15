package exif

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jdeng/goheif"
	goexif "github.com/rwcarlsen/goexif/exif"

	"orbe/internal/imaging"
)

// Metadata holds the EXIF information extracted from a photo file. Image
// dimensions are intentionally not here — the ingest pipeline takes them from
// the decoded image, which is reliable across all formats (including HEIC).
type Metadata struct {
	TakenAt     *time.Time // from EXIF DateTimeOriginal; nil if absent
	Lat         *float64   // decimal degrees; nil if no GPS
	Lng         *float64   // decimal degrees; nil if no GPS
	Alt         *float64   // meters; nil if absent
	Orientation int        // EXIF orientation 1–8; defaults to 1 (upright)
}

// Extract reads the EXIF metadata from the file at path. Missing or unreadable
// EXIF is not an error: many photos (WhatsApp, screenshots) carry none, and a
// zero-value Metadata (Orientation 1) is returned in that case.
func Extract(path string) (*Metadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("exif: open %q: %w", path, err)
	}
	defer f.Close()

	m := &Metadata{Orientation: 1}

	x, err := decode(f)
	if err != nil {
		return m, nil
	}

	if t, err := x.DateTime(); err == nil {
		m.TakenAt = &t
	}
	if lat, lng, err := x.LatLong(); err == nil {
		m.Lat = &lat
		m.Lng = &lng
	}
	if tag, err := x.Get(goexif.GPSAltitude); err == nil {
		if rat, _ := tag.Rat(0); rat != nil {
			f64, _ := rat.Float64()
			m.Alt = &f64
		}
	}
	if tag, err := x.Get(goexif.Orientation); err == nil {
		if o, err := tag.Int(0); err == nil && o >= 1 && o <= 8 {
			m.Orientation = o
		}
	}

	return m, nil
}

// decode parses the EXIF block. For JPEG/TIFF goexif reads it directly; for
// HEIC/HEIF the EXIF lives in a HEIF box that goexif can't see, so we extract
// it with goheif first.
func decode(f *os.File) (*goexif.Exif, error) {
	head := make([]byte, 12)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	if imaging.IsHEIF(head[:n]) {
		raw, err := goheif.ExtractExif(f)
		if err != nil {
			return nil, err
		}
		return goexif.Decode(bytes.NewReader(raw))
	}
	return goexif.Decode(f)
}
