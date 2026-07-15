package ingest

import (
	"context"
	"errors"
	"testing"
)

// TestResolveLocation covers the shared geocoding logic used by both the ingest
// pipeline and the re-geocode backfill: country_iso always comes from the
// offline PIP, and the online geocoder's fine name overrides place only when it
// succeeds with a non-empty result.
func TestResolveLocation(t *testing.T) {
	// Madrid: offline PIP resolves to ES / "España".
	lat, lng := 40.4153, -3.6844
	ctx := context.Background()

	cases := []struct {
		name        string
		geocoder    PlaceGeocoder
		wantCountry string
		wantPlace   string
	}{
		{"nil geocoder keeps offline country name", nil, "ES", "España"},
		{"fine name overrides place", &fakeGeocoder{place: "El Retiro, Madrid"}, "ES", "El Retiro, Madrid"},
		{"error keeps offline country name", &fakeGeocoder{err: errors.New("network down")}, "ES", "España"},
		{"empty result keeps offline country name", &fakeGeocoder{place: ""}, "ES", "España"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			country, place, _ := resolveLocation(ctx, lat, lng, tc.geocoder)
			if country != tc.wantCountry {
				t.Errorf("country = %q, want %q", country, tc.wantCountry)
			}
			if place != tc.wantPlace {
				t.Errorf("place = %q, want %q", place, tc.wantPlace)
			}
		})
	}
}
