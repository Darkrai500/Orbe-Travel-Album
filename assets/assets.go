// Package assets embeds static data files bundled into the binaries.
//
// CountriesGeoJSON is the Natural Earth 1:50m admin-0 countries dataset,
// trimmed to the ISO_A2/ISO_A2_EH/NAME/NAME_ES properties. It powers offline
// reverse geocoding in internal/geo.
package assets

import _ "embed"

//go:embed ne_50m_admin_0_countries.geojson
var CountriesGeoJSON []byte
