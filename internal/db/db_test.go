package db_test

import (
	"testing"

	"orbe/internal/db"
	"orbe/internal/dbtest"
)

func TestOpen(t *testing.T) {
	database := dbtest.Open(t)

	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM _migrations`).Scan(&count); err != nil {
		t.Fatalf("query _migrations: %v", err)
	}
	if count == 0 {
		t.Fatal("no migrations applied")
	}

	for _, table := range []string{"trips", "photos", "users", "sessions", "drive_accounts"} {
		var reg *string
		if err := database.QueryRow(`SELECT to_regclass($1)`, table).Scan(&reg); err != nil {
			t.Errorf("check table %q: %v", table, err)
		} else if reg == nil {
			t.Errorf("table %q not found", table)
		}
	}
}

func TestInsertAndQueryPhoto(t *testing.T) {
	database := dbtest.Open(t)

	p := &db.Photo{SourceID: "deadbeef01234567", Filename: "IMG_0001.jpg"}
	id, err := db.InsertPhoto(database, p)
	if err != nil {
		t.Fatalf("InsertPhoto: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero id")
	}

	got, err := db.GetPhotoBySourceID(database, "deadbeef01234567")
	if err != nil {
		t.Fatalf("GetPhotoBySourceID: %v", err)
	}
	if got == nil {
		t.Fatal("photo not found")
	}
	if got.Filename != "IMG_0001.jpg" {
		t.Errorf("filename = %q, want %q", got.Filename, "IMG_0001.jpg")
	}
}

func TestInsertDuplicateSourceID(t *testing.T) {
	database := dbtest.Open(t)

	p := &db.Photo{SourceID: "abc", Filename: "a.jpg"}
	if _, err := db.InsertPhoto(database, p); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if _, err := db.InsertPhoto(database, p); err == nil {
		t.Fatal("expected error on duplicate source_id, got nil")
	}
}

func TestPatchPhoto(t *testing.T) {
	database := dbtest.Open(t)

	id, err := db.InsertPhoto(database, &db.Photo{SourceID: "xyz", Filename: "b.jpg"})
	if err != nil {
		t.Fatalf("InsertPhoto: %v", err)
	}

	lat, lng := 40.4168, -3.7038
	caption := "Madrid, España"
	if err := db.PatchPhoto(database, id, db.PhotoPatch{Lat: &lat, Lng: &lng, Caption: &caption}); err != nil {
		t.Fatalf("PatchPhoto: %v", err)
	}

	got, err := db.GetPhotoByID(database, id)
	if err != nil {
		t.Fatalf("GetPhotoByID: %v", err)
	}
	if got.Lat == nil || *got.Lat != lat {
		t.Errorf("lat = %v, want %v", got.Lat, lat)
	}
	if got.Caption == nil || *got.Caption != caption {
		t.Errorf("caption = %v, want %q", got.Caption, caption)
	}
}

func TestListPhotosFilter(t *testing.T) {
	database := dbtest.Open(t)

	iso := "ES"
	p1 := &db.Photo{SourceID: "s1", Filename: "1.jpg", CountryISO: &iso}
	p2 := &db.Photo{SourceID: "s2", Filename: "2.jpg"}

	if _, err := db.InsertPhoto(database, p1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertPhoto(database, p2); err != nil {
		t.Fatal(err)
	}

	photos, err := db.ListPhotos(database, db.PhotoFilter{CountryISO: &iso})
	if err != nil {
		t.Fatalf("ListPhotos: %v", err)
	}
	if len(photos) != 1 {
		t.Errorf("got %d photos, want 1", len(photos))
	}
}
