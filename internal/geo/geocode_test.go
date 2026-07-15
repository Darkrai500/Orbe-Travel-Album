package geo

import "testing"

func TestReverseGeocode(t *testing.T) {
	cases := []struct {
		name      string
		lat, lng  float64
		wantISO   string
		wantPlace string
	}{
		// Coordinate from a real ingested photo (Sierra de Gredos, Spain).
		{"spain", 40.1531, -5.3576, "ES", "España"},
		{"madrid", 40.4153, -3.6844, "ES", "España"},
		// France's ISO_A2 is the "-99" sentinel in Natural Earth; the geocoder
		// must fall back to ISO_A2_EH ("FR").
		{"paris", 48.8566, 2.3522, "FR", "Francia"},
		// Mid-Atlantic ocean → no country.
		{"ocean", 0, -30, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iso, place := ReverseGeocode(c.lat, c.lng)
			if iso != c.wantISO || place != c.wantPlace {
				t.Errorf("ReverseGeocode(%v,%v) = (%q,%q), want (%q,%q)",
					c.lat, c.lng, iso, place, c.wantISO, c.wantPlace)
			}
		})
	}
}
