package web

import "embed"

// FS contains the embedded static files for the frontend.
//
//go:embed index.html orbe-data.js orbe-globe-texture.js orbe-globe.js orbe-auth.js orbe-ui.js vendor
var FS embed.FS
