package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"

	"orbe/internal/db"
	"orbe/internal/geo"
)

func (s *Server) handleListPhotos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := db.PhotoFilter{}

	if v := q.Get("trip_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "trip_id must be an integer")
			return
		}
		filter.TripID = &id
	}

	if v := q.Get("country"); v != "" {
		filter.CountryISO = &v
	}

	if v := q.Get("bbox"); v != "" {
		bbox, err := parseBBox(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bbox must be minLat,minLng,maxLat,maxLng")
			return
		}
		filter.BBox = bbox
	}

	photos, err := db.ListPhotos(s.db, filter)
	if err != nil {
		log.Printf("list photos: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to list photos")
		return
	}
	if photos == nil {
		photos = []*db.Photo{} // never return null in JSON
	}
	writeJSON(w, http.StatusOK, photos)
}

func (s *Server) handlePatchPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "id must be an integer")
		return
	}

	existing, err := db.GetPhotoByID(s.db, id)
	if err != nil {
		log.Printf("patch photo %d: get: %v", id, err)
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "photo not found")
		return
	}

	var body struct {
		Lat     *float64 `json:"lat"`
		Lng     *float64 `json:"lng"`
		Caption *string  `json:"caption"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	patch := db.PhotoPatch{Lat: body.Lat, Lng: body.Lng, Caption: body.Caption}
	if err := db.PatchPhoto(s.db, id, patch); err != nil {
		log.Printf("patch photo %d: update: %v", id, err)
		writeError(w, http.StatusInternalServerError, "failed to update photo")
		return
	}

	updated, err := db.GetPhotoByID(s.db, id)
	if err != nil {
		log.Printf("patch photo %d: refetch: %v", id, err)
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}

	// When the coordinates change, re-derive the location so the photo is
	// categorized immediately (country filters, place label) instead of staying
	// NULL — the common case is placing a GPS-less WhatsApp/screenshot photo on
	// the globe. We use only the offline point-in-polygon dataset here: no network
	// on the request path. Fine-grained online names ("La Alhambra, Granada") are
	// filled in by the --regeocode pass, which already runs the online geocoder.
	if body.Lat != nil || body.Lng != nil {
		s.regeocodePatched(id, updated)
	}

	writeJSON(w, http.StatusOK, updated)
}

// regeocodePatched refreshes country_iso/place for a photo whose coordinates
// just changed, mutating p in place to match what it persists. It never
// downgrades a more specific existing place to the bare country name unless the
// photo moved to a different country (where the old place is genuinely stale).
// Geocoding/DB errors are non-fatal: the coordinate edit itself already
// succeeded, so we log and leave the location as-is.
func (s *Server) regeocodePatched(id int64, p *db.Photo) {
	if p.Lat == nil || p.Lng == nil {
		return
	}
	iso, countryName := geo.ReverseGeocode(*p.Lat, *p.Lng)

	existingISO := ""
	if p.CountryISO != nil {
		existingISO = *p.CountryISO
	}

	newISO := iso
	if newISO == "" {
		newISO = existingISO // unresolvable (ocean / null island): keep what we had
	}

	var newPlace string
	switch {
	case iso != "" && iso != existingISO:
		// Moved to a different country — the previous place is stale.
		newPlace = countryName
	case p.Place != nil && *p.Place != "":
		newPlace = *p.Place // same country: keep the (possibly fine-grained) place
	default:
		newPlace = countryName
	}

	var ci, pl *string
	if newISO != "" {
		ci = &newISO
	}
	if newPlace != "" {
		pl = &newPlace
	}
	// Nothing to write, or nothing changed — skip the UPDATE (and don't clobber
	// existing data with NULL when the coordinate is unresolvable).
	if (ci == nil && pl == nil) || (eqStrPtr(ci, p.CountryISO) && eqStrPtr(pl, p.Place)) {
		return
	}
	if err := db.UpdatePhotoLocation(s.db, id, ci, pl); err != nil {
		log.Printf("patch photo %d: regeocode: %v", id, err)
		return
	}
	p.CountryISO, p.Place = ci, pl
}

// eqStrPtr reports whether two optional strings are equal, treating nil as
// distinct from a non-nil pointer (nil == nil).
func eqStrPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// parseBBox parses "minLat,minLng,maxLat,maxLng" into a [4]float64 pointer.
func parseBBox(s string) (*[4]float64, error) {
	parts := strings.SplitN(s, ",", 5)
	if len(parts) != 4 {
		return nil, strconv.ErrSyntax
	}
	var bbox [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil, err
		}
		bbox[i] = f
	}
	return &bbox, nil
}
