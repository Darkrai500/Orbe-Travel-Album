package ingest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"orbe/internal/db"
	"orbe/internal/exif"
	"orbe/internal/geo"
	"orbe/internal/imaging"
	"orbe/internal/storage"
)

// PlaceGeocoder resolves a fine-grained place label for a coordinate
// (e.g. "La Alhambra, Granada"). Implementations may hit the network. A nil
// PlaceGeocoder disables online lookups, leaving the photo with the offline
// country-level place name (e.g. "España").
type PlaceGeocoder interface {
	Place(ctx context.Context, lat, lng float64) (string, error)
}

// resolveLocation geocodes a coordinate. country_iso (and a country-name
// fallback for place) always come from the offline point-in-polygon dataset so
// the data is usable without network. When geocoder is non-nil and returns a
// non-empty fine-grained label, it overrides place; a nil geocoder or an empty
// result leaves place at the offline country name. The online geocoder's error
// (if any) is returned so callers can surface it rather than silently degrading
// to country-level names.
func resolveLocation(ctx context.Context, lat, lng float64, geocoder PlaceGeocoder) (countryISO, place string, geoErr error) {
	countryISO, place = geo.ReverseGeocode(lat, lng)
	if geocoder != nil {
		fine, err := geocoder.Place(ctx, lat, lng)
		if err != nil {
			geoErr = err
		} else if fine != "" {
			place = fine
		}
	}
	return countryISO, place, geoErr
}

// ProcessFile runs the full ingestion pipeline for a single image file,
// storing the file's base name as the photo's filename. Pass nil for geocoder
// to skip online place resolution. addedBy attributes the photo to a user
// (nil leaves it unattributed).
// Returns (true, nil, nil) when the file is already in the database (skipped),
// (false, photo, nil) on success, or (false, nil, err) on failure.
func ProcessFile(path string, database *sql.DB, store storage.Store, geocoder PlaceGeocoder, addedBy *int64) (skipped bool, photo *db.Photo, err error) {
	return ProcessNamedFile(path, filepath.Base(path), database, store, geocoder, addedBy)
}

// ProcessNamedFile is like ProcessFile but records displayName as the photo's
// filename. The Drive sync uses this because path is a temp file whose base
// name ("orbe-drive-<id>") is not the original photo name.
func ProcessNamedFile(path, displayName string, database *sql.DB, store storage.Store, geocoder PlaceGeocoder, addedBy *int64) (skipped bool, photo *db.Photo, err error) {
	// Compute content hash → source ID.
	f, err := os.Open(path)
	if err != nil {
		return false, nil, fmt.Errorf("open for hash: %w", err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		f.Close()
		return false, nil, fmt.Errorf("hash: %w", err)
	}
	f.Close()
	sourceID := fmt.Sprintf("%x", h.Sum(nil))[:32]

	existing, err := db.GetPhotoBySourceID(database, sourceID)
	if err != nil {
		return false, nil, fmt.Errorf("check source id: %w", err)
	}
	if existing != nil {
		return true, nil, nil
	}

	meta, err := exif.Extract(path)
	if err != nil {
		return false, nil, fmt.Errorf("exif extract: %w", err)
	}

	ctx := context.Background()

	var countryISO, place string
	if meta.Lat != nil && meta.Lng != nil {
		var geoErr error
		countryISO, place, geoErr = resolveLocation(ctx, *meta.Lat, *meta.Lng, geocoder)
		if geoErr != nil {
			// Best-effort: the photo still ingests with the country-level place,
			// but log so a recurring outage is visible rather than silent.
			log.Printf("ingest: online geocode failed for %s (%.5f,%.5f): %v — using %q",
				displayName, *meta.Lat, *meta.Lng, geoErr, place)
		}
	}

	img, err := imaging.DecodeImage(path)
	if err != nil {
		return false, nil, fmt.Errorf("image decode: %w", err)
	}
	img = imaging.ApplyOrientation(img, meta.Orientation)
	bounds := img.Bounds()

	tmpDir, err := os.MkdirTemp("", "orbe-ingest-*")
	if err != nil {
		return false, nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	derivs, err := imaging.GenerateDerivatives(img, tmpDir, sourceID[:8])
	if err != nil {
		return false, nil, fmt.Errorf("generate derivatives: %w", err)
	}

	urlThumb, err := store.Put(ctx, sourceID[:8]+"_thumb.webp", derivs.ThumbPath)
	if err != nil {
		return false, nil, fmt.Errorf("store thumb: %w", err)
	}
	urlMedium, err := store.Put(ctx, sourceID[:8]+"_medium.webp", derivs.MediumPath)
	if err != nil {
		return false, nil, fmt.Errorf("store medium: %w", err)
	}
	urlFull, err := store.Put(ctx, sourceID[:8]+"_full.webp", derivs.FullPath)
	if err != nil {
		return false, nil, fmt.Errorf("store full: %w", err)
	}

	bh, err := imaging.ComputeBlurhash(img)
	if err != nil {
		return false, nil, fmt.Errorf("compute blurhash: %w", err)
	}

	p := &db.Photo{
		SourceID:  sourceID,
		Filename:  displayName,
		Lat:       meta.Lat,
		Lng:       meta.Lng,
		Alt:       meta.Alt,
		Blurhash:  &bh,
		URLThumb:  &urlThumb,
		URLMedium: &urlMedium,
		URLFull:   &urlFull,
		AddedBy:   addedBy,
	}

	if meta.TakenAt != nil {
		s := meta.TakenAt.UTC().Format(time.RFC3339)
		p.TakenAt = &s
	}
	if pw := int64(bounds.Dx()); pw > 0 {
		p.Width = &pw
	}
	if ph := int64(bounds.Dy()); ph > 0 {
		p.Height = &ph
	}
	if countryISO != "" {
		p.CountryISO = &countryISO
	}
	if place != "" {
		p.Place = &place
	}

	id, err := db.InsertPhoto(database, p)
	if err != nil {
		return false, nil, fmt.Errorf("insert photo: %w", err)
	}
	p.ID = id
	return false, p, nil
}
