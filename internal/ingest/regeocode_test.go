package ingest

import (
	"context"
	"errors"
	"testing"

	"orbe/internal/db"
	"orbe/internal/dbtest"
)

// fakeGeocoder is a PlaceGeocoder that returns a fixed label (or error) and
// counts calls.
type fakeGeocoder struct {
	place string
	err   error
	calls int
}

func (f *fakeGeocoder) Place(ctx context.Context, lat, lng float64) (string, error) {
	f.calls++
	return f.place, f.err
}

// TestRegeocodePlaces runs the backfill against a real SQLite DB: a photo with
// coordinates gets its place overwritten by the geocoder (and country_iso from
// the offline PIP), a coordinate-less photo is left untouched, and a nil
// geocoder falls back to the offline country name.
func TestRegeocodePlaces(t *testing.T) {
	database := dbtest.Open(t)

	// Photo A: Madrid coordinates with a stale country-level place.
	madridLat, madridLng := 40.4153, -3.6844
	stale := "España"
	idA, err := db.InsertPhoto(database, &db.Photo{
		SourceID: "aaaaaaaa", Filename: "a.jpg",
		Lat: &madridLat, Lng: &madridLng, Place: &stale,
	})
	if err != nil {
		t.Fatalf("insert A: %v", err)
	}

	// Photo B: no coordinates — must be left untouched.
	idB, err := db.InsertPhoto(database, &db.Photo{SourceID: "bbbbbbbb", Filename: "b.jpg"})
	if err != nil {
		t.Fatalf("insert B: %v", err)
	}

	fg := &fakeGeocoder{place: "El Retiro, Madrid"}
	stats, err := RegeocodePlaces(context.Background(), database, fg)
	if err != nil {
		t.Fatalf("RegeocodePlaces: %v", err)
	}
	if stats.Updated != 1 || stats.Fine != 1 {
		t.Errorf("stats = %s, want 1 updated / 1 fine-grained", stats)
	}
	if fg.calls != 1 {
		t.Errorf("geocoder called %d times, want 1 (coordinate-less photo must be skipped)", fg.calls)
	}

	a, err := db.GetPhotoByID(database, idA)
	if err != nil {
		t.Fatalf("get A: %v", err)
	}
	if a.Place == nil || *a.Place != "El Retiro, Madrid" {
		t.Errorf("A place = %v, want %q", a.Place, "El Retiro, Madrid")
	}
	if a.CountryISO == nil || *a.CountryISO != "ES" {
		t.Errorf("A country_iso = %v, want ES", a.CountryISO)
	}

	b, err := db.GetPhotoByID(database, idB)
	if err != nil {
		t.Fatalf("get B: %v", err)
	}
	if b.Place != nil {
		t.Errorf("B place = %v, want nil (untouched)", b.Place)
	}

	// nil geocoder → a more specific existing place must NOT be downgraded to the
	// bare country name. Re-running the backfill (offline-only, or after a network
	// failure) must never lose names a previous run resolved.
	stats2, err := RegeocodePlaces(context.Background(), database, nil)
	if err != nil {
		t.Fatalf("RegeocodePlaces(nil): %v", err)
	}
	if stats2.Updated != 0 || stats2.Preserved != 1 {
		t.Errorf("stats = %s, want 0 updated / 1 preserved (no downgrade)", stats2)
	}
	a2, err := db.GetPhotoByID(database, idA)
	if err != nil {
		t.Fatalf("get A again: %v", err)
	}
	if a2.Place == nil || *a2.Place != "El Retiro, Madrid" {
		t.Errorf("A place after nil regeocode = %v, want %q (preserved, not downgraded)", a2.Place, "El Retiro, Madrid")
	}
}

// TestRegeocodePlacesOnlineErrorKeepsPlace guards the data-loss path that the
// user actually hit: when the online geocoder errors (e.g. a transient
// Nominatim 429/403), a photo that already has a fine-grained place must keep
// it rather than being overwritten with the country name — and the failure must
// be counted, not swallowed.
func TestRegeocodePlacesOnlineErrorKeepsPlace(t *testing.T) {
	database := dbtest.Open(t)

	lat, lng := 40.4153, -3.6844 // Madrid → offline "España"
	fine := "El Retiro, Madrid"
	id, err := db.InsertPhoto(database, &db.Photo{
		SourceID: "eeeeeeee", Filename: "e.jpg",
		Lat: &lat, Lng: &lng, Place: &fine,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	fg := &fakeGeocoder{err: errors.New("429 Too Many Requests")}
	stats, err := RegeocodePlaces(context.Background(), database, fg)
	if err != nil {
		t.Fatalf("RegeocodePlaces: %v", err)
	}
	if stats.OnlineErr != 1 {
		t.Errorf("stats.OnlineErr = %d, want 1 (failure must be counted, not swallowed)", stats.OnlineErr)
	}
	if stats.Preserved != 1 {
		t.Errorf("stats.Preserved = %d, want 1", stats.Preserved)
	}

	p, err := db.GetPhotoByID(database, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if p.Place == nil || *p.Place != fine {
		t.Errorf("place after failed online regeocode = %v, want %q (must not downgrade to country)", p.Place, fine)
	}
	// country_iso is still backfilled from the always-available offline dataset.
	if p.CountryISO == nil || *p.CountryISO != "ES" {
		t.Errorf("country_iso = %v, want ES", p.CountryISO)
	}
}

// TestRegeocodePlacesNoClobber guards the data-loss path: a coordinate the
// offline dataset cannot resolve (mid-ocean) must leave the row's existing
// country/place untouched rather than nulling them.
func TestRegeocodePlacesNoClobber(t *testing.T) {
	database := dbtest.Open(t)

	// Mid-Atlantic coordinates: ReverseGeocode returns ("", "").
	oceanLat, oceanLng := 0.0, -30.0
	iso, place := "PT", "Lugar antiguo"
	id, err := db.InsertPhoto(database, &db.Photo{
		SourceID: "cccccccc", Filename: "c.jpg",
		Lat: &oceanLat, Lng: &oceanLng, CountryISO: &iso, Place: &place,
	})
	if err != nil {
		t.Fatalf("insert C: %v", err)
	}

	stats, err := RegeocodePlaces(context.Background(), database, nil)
	if err != nil {
		t.Fatalf("RegeocodePlaces: %v", err)
	}
	if stats.Updated != 0 {
		t.Errorf("updated %d photos, want 0 (unresolved coordinate must be skipped)", stats.Updated)
	}

	c, err := db.GetPhotoByID(database, id)
	if err != nil {
		t.Fatalf("get C: %v", err)
	}
	if c.CountryISO == nil || *c.CountryISO != "PT" {
		t.Errorf("C country_iso = %v, want PT (must not be clobbered)", c.CountryISO)
	}
	if c.Place == nil || *c.Place != "Lugar antiguo" {
		t.Errorf("C place = %v, want %q (must not be clobbered)", c.Place, "Lugar antiguo")
	}
}

// TestRegeocodePlacesContextCancel verifies the per-photo cancellation check:
// a cancelled context stops the backfill and returns ctx.Err() with the
// partial count.
func TestRegeocodePlacesContextCancel(t *testing.T) {
	database := dbtest.Open(t)

	lat, lng := 40.4153, -3.6844
	for i, src := range []string{"d0000000", "d1000000"} {
		if _, err := db.InsertPhoto(database, &db.Photo{
			SourceID: src, Filename: "d.jpg", Lat: &lat, Lng: &lng,
		}); err != nil {
			t.Fatalf("insert d%d: %v", i, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // pre-cancel: the loop must bail on the first iteration

	fg := &fakeGeocoder{place: "Madrid"}
	stats, err := RegeocodePlaces(ctx, database, fg)
	if err != context.Canceled {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if stats.Updated != 0 {
		t.Errorf("updated %d photos, want 0 (cancelled before first update)", stats.Updated)
	}
	if fg.calls != 0 {
		t.Errorf("geocoder called %d times, want 0 (cancelled before any lookup)", fg.calls)
	}
}
