package ingest

import (
	"context"
	"database/sql"
	"fmt"
	"log"

	"orbe/internal/db"
	"orbe/internal/geo"
)

// RegeocodeStats summarizes a re-geocode backfill run so callers can tell
// whether the online lookups actually took effect (rather than silently
// falling back to country names). Fine counts photos that got a fine-grained
// online place this run; OnlineErr counts lookups that failed — a non-zero
// OnlineErr with Fine==0 means the network/geocoder was unavailable, not that
// there were no precise names to find.
type RegeocodeStats struct {
	Fine      int // resolved to a fine-grained online place name this run
	Preserved int // kept an existing place (online unavailable / no improvement)
	Country   int // set to the offline country name (no prior place, no fine name)
	Skipped   int // coordinates the offline dataset couldn't resolve, no prior data
	OnlineErr int // online geocoder lookups that returned an error
	Updated   int // rows actually written to the DB
}

func (s RegeocodeStats) String() string {
	return fmt.Sprintf("%d fine-grained, %d kept, %d country-only, %d unresolved, %d online errors (%d rows updated)",
		s.Fine, s.Preserved, s.Country, s.Skipped, s.OnlineErr, s.Updated)
}

// RegeocodePlaces re-runs geocoding for every photo that has coordinates,
// refreshing country_iso from the offline point-in-polygon dataset and place
// from the supplied geocoder. country_iso always comes from the offline data;
// place is upgraded to the geocoder's fine-grained name when it succeeds. Use
// it once after changing the geocoding strategy to backfill photos ingested
// under the old one.
//
// It never downgrades: when the online lookup fails or returns nothing, an
// existing (more specific) place is kept rather than being overwritten with the
// bare country name. This makes the backfill safe to re-run after a transient
// network failure — a partial run can be repeated to fill in the gaps without
// losing names a previous run already resolved.
func RegeocodePlaces(ctx context.Context, database *sql.DB, geocoder PlaceGeocoder) (RegeocodeStats, error) {
	var stats RegeocodeStats

	photos, err := db.ListPhotos(database, db.PhotoFilter{})
	if err != nil {
		return stats, fmt.Errorf("regeocode: list photos: %w", err)
	}

	for _, p := range photos {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		if p.Lat == nil || p.Lng == nil {
			continue
		}

		countryISO, countryName := geo.ReverseGeocode(*p.Lat, *p.Lng)

		var fine string
		if geocoder != nil {
			f, err := geocoder.Place(ctx, *p.Lat, *p.Lng)
			if err != nil {
				// Surface the failure instead of swallowing it: a silent fallback
				// to the country name is exactly what makes a "successful" run
				// look like nothing happened.
				stats.OnlineErr++
				log.Printf("regeocode: online geocode failed for photo %d (%.5f,%.5f): %v",
					p.ID, *p.Lat, *p.Lng, err)
			} else {
				fine = f
			}
		}

		// Pick the new place, never downgrading a more specific existing place to
		// the bare country name when the online lookup didn't improve on it.
		newPlace := ""
		switch {
		case fine != "":
			newPlace = fine
			stats.Fine++
		case ptrNonEmpty(p.Place):
			newPlace = *p.Place
			stats.Preserved++
		case countryName != "":
			newPlace = countryName
			stats.Country++
		default:
			// No fine name, no prior place, and offline couldn't resolve (ocean).
			stats.Skipped++
		}

		// country_iso always comes from the offline dataset; keep the existing
		// value when the point is unresolvable rather than nulling it.
		newISO := countryISO
		if newISO == "" && ptrNonEmpty(p.CountryISO) {
			newISO = *p.CountryISO
		}

		// Nothing to write, or nothing would change — skip the UPDATE.
		if newISO == "" && newPlace == "" {
			continue
		}
		if samePtr(newISO, p.CountryISO) && samePtr(newPlace, p.Place) {
			continue
		}

		var ci, pl *string
		if newISO != "" {
			ci = &newISO
		}
		if newPlace != "" {
			pl = &newPlace
		}
		if err := db.UpdatePhotoLocation(database, p.ID, ci, pl); err != nil {
			return stats, err
		}
		stats.Updated++
	}
	return stats, nil
}

func ptrNonEmpty(p *string) bool {
	return p != nil && *p != ""
}

// samePtr reports whether the optional column p already holds the value s
// (treating a nil column as the empty string).
func samePtr(s string, p *string) bool {
	if p == nil {
		return s == ""
	}
	return *p == s
}
