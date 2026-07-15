// Command migrate imports an existing single-user SQLite database into the new
// multiuser PostgreSQL database, attributing all trips and photos to the
// primary account and migrating the global Google Drive
// connection into that user's per-user drive_account.
//
// It is a one-time tool. Run it once after standing up Postgres:
//
//	migrate \
//	  -sqlite ./data/orbe.db \
//	  -database-url postgres://orbe:orbe@localhost:5432/orbe?sslmode=disable \
//	  -drive-credentials ./client_secret.json \
//	  -drive-token ./data/gdrive_token.json \
//	  -drive-folder-id 1A2B3C... \
//	  -images-src ./data/images -images-dst /data/images
//
// Image files themselves are not stored in the database — only their URLs. Use
// -images-src/-images-dst to copy the derived WebP files into the server's
// images directory (or copy them yourself).
package main

import (
	"database/sql"
	"flag"
	"io"
	"log"
	"os"
	"path/filepath"

	"orbe/internal/db"
	"orbe/internal/drive"

	_ "modernc.org/sqlite"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	sqlitePath := flag.String("sqlite", "./data/orbe.db", "path to the existing SQLite database")
	dsn := flag.String("database-url", env("ORBE_DATABASE_URL", env("DATABASE_URL", "")), "PostgreSQL connection string")
	user := flag.String("user", env("ORBE_PRIMARY_USER", "owner"), "username of the primary account to attribute data to")
	name := flag.String("name", env("ORBE_PRIMARY_NAME", "Album Owner"), "display name of the primary account")
	driveCreds := flag.String("drive-credentials", "", "path to the old OAuth client_secret JSON (optional)")
	driveToken := flag.String("drive-token", "", "path to the old saved Drive token JSON (optional)")
	driveFolder := flag.String("drive-folder-id", "", "the old watched Drive folder ID (optional)")
	imagesSrc := flag.String("images-src", "", "source directory of derived images to copy (optional)")
	imagesDst := flag.String("images-dst", "", "destination directory for derived images (optional)")
	flag.Parse()

	if *dsn == "" {
		log.Fatal("set ORBE_DATABASE_URL (or DATABASE_URL), or pass --database-url")
	}

	// Target: Postgres (Open also applies migrations, so the schema is ready).
	pg, err := db.Open(*dsn)
	if err != nil {
		log.Fatalf("open postgres: %v", err)
	}
	defer pg.Close()

	// Source: the old SQLite file (read-only intent).
	lite, err := sql.Open("sqlite", *sqlitePath)
	if err != nil {
		log.Fatalf("open sqlite: %v", err)
	}
	defer lite.Close()
	if err := lite.Ping(); err != nil {
		log.Fatalf("open sqlite %s: %v", *sqlitePath, err)
	}

	owner, _, err := db.EnsureUser(pg, *user, *name, true)
	if err != nil {
		log.Fatalf("seed primary user: %v", err)
	}
	log.Printf("attributing imported data to %q (id %d)", owner.Username, owner.ID)

	covers, err := importTrips(lite, pg, owner.ID)
	if err != nil {
		log.Fatalf("import trips: %v", err)
	}
	nPhotos, err := importPhotos(lite, pg, owner.ID)
	if err != nil {
		log.Fatalf("import photos: %v", err)
	}
	if err := applyCovers(pg, covers); err != nil {
		log.Fatalf("set trip covers: %v", err)
	}
	if err := resetSequences(pg); err != nil {
		log.Fatalf("reset sequences: %v", err)
	}
	log.Printf("imported %d trips, %d photos", len(covers), nPhotos)

	if err := importDrive(lite, pg, owner.ID, *driveCreds, *driveToken, *driveFolder); err != nil {
		log.Fatalf("import drive connection: %v", err)
	}

	if *imagesSrc != "" && *imagesDst != "" {
		n, err := copyImages(*imagesSrc, *imagesDst)
		if err != nil {
			log.Fatalf("copy images: %v", err)
		}
		log.Printf("copied %d image files from %s to %s", n, *imagesSrc, *imagesDst)
	}

	log.Println("migration complete")
}

// importTrips copies all trips preserving IDs and returns the cover_photo_id map
// to apply once photos exist.
func importTrips(lite, pg *sql.DB, ownerID int64) (map[int64]int64, error) {
	rows, err := lite.Query(`SELECT id, name, start_date, end_date, cover_photo_id FROM trips`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	covers := map[int64]int64{}
	for rows.Next() {
		var id int64
		var name string
		var startDate, endDate sql.NullString
		var cover sql.NullInt64
		if err := rows.Scan(&id, &name, &startDate, &endDate, &cover); err != nil {
			return nil, err
		}
		if _, err := pg.Exec(
			`INSERT INTO trips (id, name, start_date, end_date, added_by) VALUES ($1, $2, $3, $4, $5)`,
			id, name, startDate, endDate, ownerID,
		); err != nil {
			return nil, err
		}
		if cover.Valid {
			covers[id] = cover.Int64
		}
	}
	return covers, rows.Err()
}

func importPhotos(lite, pg *sql.DB, ownerID int64) (int, error) {
	rows, err := lite.Query(`SELECT id, source_id, filename, taken_at, lat, lng, alt,
		country_iso, place, caption, trip_id, blurhash, width, height,
		url_thumb, url_medium, url_full, created_at FROM photos`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	n := 0
	for rows.Next() {
		var id int64
		var sourceID, filename string
		var takenAt sql.NullString
		var lat, lng, alt sql.NullFloat64
		var countryISO, place, caption sql.NullString
		var tripID sql.NullInt64
		var blurhash sql.NullString
		var width, height sql.NullInt64
		var urlThumb, urlMedium, urlFull sql.NullString
		var createdAt string
		if err := rows.Scan(&id, &sourceID, &filename, &takenAt, &lat, &lng, &alt,
			&countryISO, &place, &caption, &tripID, &blurhash, &width, &height,
			&urlThumb, &urlMedium, &urlFull, &createdAt); err != nil {
			return n, err
		}
		if _, err := pg.Exec(`INSERT INTO photos
			(id, source_id, filename, taken_at, lat, lng, alt, country_iso, place, caption,
			 trip_id, blurhash, width, height, url_thumb, url_medium, url_full, added_by, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			id, sourceID, filename, takenAt, lat, lng, alt, countryISO, place, caption,
			tripID, blurhash, width, height, urlThumb, urlMedium, urlFull, ownerID, createdAt,
		); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

func applyCovers(pg *sql.DB, covers map[int64]int64) error {
	for tripID, photoID := range covers {
		if _, err := pg.Exec(`UPDATE trips SET cover_photo_id = $1 WHERE id = $2`, photoID, tripID); err != nil {
			return err
		}
	}
	return nil
}

// resetSequences advances the identity sequences past the imported IDs so new
// inserts don't collide.
func resetSequences(pg *sql.DB) error {
	for _, table := range []string{"trips", "photos"} {
		if _, err := pg.Exec(
			`SELECT setval(pg_get_serial_sequence($1, 'id'), GREATEST((SELECT COALESCE(MAX(id), 0) FROM `+table+`), 1))`,
			table,
		); err != nil {
			return err
		}
	}
	return nil
}

// importDrive migrates the old global Drive connection into the primary user's
// drive_account. The old page token lived in the metadata table.
func importDrive(lite, pg *sql.DB, ownerID int64, credsPath, tokenPath, folderID string) error {
	if credsPath == "" || tokenPath == "" || folderID == "" {
		log.Println("drive: skipping (need -drive-credentials, -drive-token and -drive-folder-id)")
		return nil
	}
	creds, err := os.ReadFile(credsPath)
	if err != nil {
		return err
	}
	// Validate the credentials parse as an OAuth client config.
	if _, err := drive.ConfigFromJSON(creds, ""); err != nil {
		return err
	}
	tokBytes, err := os.ReadFile(tokenPath)
	if err != nil {
		return err
	}
	if _, err := drive.ParseToken(tokBytes); err != nil {
		return err
	}

	var pageToken sql.NullString
	_ = lite.QueryRow(`SELECT value FROM metadata WHERE key = 'drive_page_token'`).Scan(&pageToken)

	credsStr := string(creds)
	tokStr := string(tokBytes)
	acc := &db.DriveAccount{
		UserID:          ownerID,
		CredentialsJSON: &credsStr,
		TokenJSON:       &tokStr,
		FolderID:        &folderID,
		PageToken:       pageToken.String,
		Enabled:         true,
	}
	if err := db.UpsertDriveAccount(pg, acc); err != nil {
		return err
	}
	log.Printf("drive: migrated connection for %q (folder %s)", folderID, folderID)
	return nil
}

// copyImages copies files from src into dst (recursively), skipping files that
// already exist at the destination. Returns the number of files copied.
func copyImages(src, dst string) (int, error) {
	n := 0
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if _, err := os.Stat(target); err == nil {
			return nil // already present
		}
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		defer out.Close()
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}
