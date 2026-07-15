package geo

import (
	"fmt"
	"sync"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/geojson"
	"github.com/paulmach/orb/planar"

	"orbe/assets"
)

// ReverseGeocode returns the ISO 3166-1 alpha-2 country code and a localized
// (Spanish) place name for the given latitude and longitude, by point-in-polygon
// against the embedded Natural Earth countries dataset.
//
// Resolution is country-level: place is the country name (e.g. "España"). Both
// values are empty when the point falls in the ocean or the dataset fails to
// load.
func ReverseGeocode(lat, lng float64) (countryISO, place string) {
	idx, err := countryIndex()
	if err != nil {
		return "", ""
	}
	pt := orb.Point{lng, lat}
	for i := range idx {
		c := &idx[i]
		for _, pb := range c.polys {
			// Cheap bbox reject before the full ray-cast; orb recomputes ring
			// bounds on every PolygonContains call, so precomputed bounds matter.
			if !pb.bound.Contains(pt) {
				continue
			}
			if planar.PolygonContains(pb.poly, pt) {
				return c.iso2, c.name
			}
		}
	}
	return "", ""
}

type polyBound struct {
	poly  orb.Polygon
	bound orb.Bound
}

type country struct {
	iso2  string
	name  string
	polys []polyBound
}

var (
	countriesOnce sync.Once
	countries     []country
	countriesErr  error
)

// countryIndex lazily parses the embedded GeoJSON into a flat list of country
// polygons with precomputed bounds. Parsing once and caching keeps per-photo
// geocoding cheap.
func countryIndex() ([]country, error) {
	countriesOnce.Do(func() {
		fc, err := geojson.UnmarshalFeatureCollection(assets.CountriesGeoJSON)
		if err != nil {
			countriesErr = fmt.Errorf("geo: parse countries geojson: %w", err)
			return
		}
		for _, f := range fc.Features {
			iso2 := isoA2(f.Properties)
			if iso2 == "" {
				continue
			}
			c := country{iso2: iso2, name: placeName(f.Properties)}
			switch g := f.Geometry.(type) {
			case orb.Polygon:
				c.polys = append(c.polys, polyBound{g, g.Bound()})
			case orb.MultiPolygon:
				for _, p := range g {
					c.polys = append(c.polys, polyBound{p, p.Bound()})
				}
			}
			if len(c.polys) > 0 {
				countries = append(countries, c)
			}
		}
		if len(countries) == 0 {
			// Embedded data is immutable; an empty index means a bad/empty
			// re-export. Fail loudly rather than geocoding everything to nothing.
			countriesErr = fmt.Errorf("geo: countries dataset produced no usable polygons")
		}
	})
	return countries, countriesErr
}

// isoA2 returns the alpha-2 code, preferring ISO_A2 but falling back to
// ISO_A2_EH when ISO_A2 is the Natural Earth "-99" sentinel (e.g. France).
// A comma-ok lookup avoids orb's MustString, which panics on a non-string value.
func isoA2(p geojson.Properties) string {
	if v := propString(p, "ISO_A2"); v != "" && v != "-99" {
		return v
	}
	if v := propString(p, "ISO_A2_EH"); v != "" && v != "-99" {
		return v
	}
	return ""
}

func placeName(p geojson.Properties) string {
	if v := propString(p, "NAME_ES"); v != "" {
		return v
	}
	return propString(p, "NAME")
}

func propString(p geojson.Properties, key string) string {
	if v, ok := p[key].(string); ok {
		return v
	}
	return ""
}
