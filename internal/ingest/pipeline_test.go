package ingest

import (
	"path/filepath"
	"testing"

	"orbe/internal/dbtest"
	"orbe/internal/storage"
)

// TestProcessFileHEIC runs a real HEIC file through the whole pipeline against
// a real SQLite DB and local storage, verifying that iPhone-style HEIC photos
// ingest successfully (decode → derivatives → blurhash → row).
func TestProcessFileHEIC(t *testing.T) {
	dir := t.TempDir()
	database := dbtest.Open(t)

	store, err := storage.NewLocal(filepath.Join(dir, "images"), "/images")
	if err != nil {
		t.Fatalf("storage.NewLocal: %v", err)
	}

	skipped, photo, err := ProcessFile("testdata/sample.heic", database, store, nil, nil)
	if err != nil {
		t.Fatalf("ProcessFile(heic): %v", err)
	}
	if skipped {
		t.Fatal("first ingest should not be skipped")
	}
	if photo == nil {
		t.Fatal("expected a photo")
	}
	if photo.Filename != "sample.heic" {
		t.Errorf("filename = %q, want sample.heic", photo.Filename)
	}
	if photo.Width == nil || photo.Height == nil || *photo.Width != 48 || *photo.Height != 32 {
		t.Errorf("dims = %v x %v, want 48x32", photo.Width, photo.Height)
	}
	if photo.Blurhash == nil || *photo.Blurhash == "" {
		t.Error("expected a blurhash")
	}
	if photo.URLThumb == nil || photo.URLMedium == nil || photo.URLFull == nil {
		t.Error("expected derivative URLs")
	}

	// Re-ingesting the same content must be deduped via source_id.
	skipped2, _, err := ProcessFile("testdata/sample.heic", database, store, nil, nil)
	if err != nil {
		t.Fatalf("second ProcessFile: %v", err)
	}
	if !skipped2 {
		t.Error("re-ingest of identical content should be skipped")
	}
}

func TestIsSupportedImage(t *testing.T) {
	cases := map[string]bool{
		"a.jpg": true, "b.JPEG": true, "c.png": true,
		"d.heic": true, "e.HEIF": true,
		"f.gif": false, "g.mov": false, "noext": false,
		"/some/path/IMG_0001.HEIC": true,
	}
	for name, want := range cases {
		if got := IsSupportedImage(name); got != want {
			t.Errorf("IsSupportedImage(%q) = %v, want %v", name, got, want)
		}
	}
}
