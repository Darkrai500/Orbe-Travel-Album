package ingest

import (
	"path/filepath"
	"strings"
)

// supportedExts are the image file extensions the pipeline can ingest.
// HEIC/HEIF cover modern iPhone photos.
var supportedExts = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".heic": true,
	".heif": true,
}

// IsSupportedImage reports whether name's extension is one the ingest pipeline
// can process. It is used by both the local CLI walk and the Drive sync.
func IsSupportedImage(name string) bool {
	return supportedExts[strings.ToLower(filepath.Ext(name))]
}
