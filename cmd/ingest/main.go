package main

import (
	"context"
	"flag"
	"log"
	"os"
	"path/filepath"

	"orbe/internal/db"
	"orbe/internal/geo"
	"orbe/internal/ingest"
	"orbe/internal/storage"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	dsn := flag.String("database-url", env("ORBE_DATABASE_URL", env("DATABASE_URL", "")),
		"PostgreSQL connection string (or set ORBE_DATABASE_URL / DATABASE_URL)")
	dir := flag.String("dir", "", "directory of photos to ingest (required unless -regeocode)")
	imagesDir := flag.String("images", env("ORBE_IMAGES_DIR", "./data/images"), "directory to store derived images")
	baseURL := flag.String("base-url", env("ORBE_BASE_URL", "/images"), "URL prefix for image paths")
	user := flag.String("user", env("ORBE_PRIMARY_USER", "owner"), "username to attribute ingested photos to (created if missing)")
	geocode := flag.Bool("geocode", true, "resolve fine-grained place names via online reverse geocoding (Nominatim)")
	geocodeEndpoint := flag.String("geocode-endpoint", "", "reverse-geocoding endpoint (default: public Nominatim)")
	geocodeUA := flag.String("geocode-user-agent", "", "User-Agent for geocoding requests (Nominatim policy requires identifying your app/contact)")
	geocodeLang := flag.String("geocode-lang", "es", "Accept-Language for place names")
	regeocode := flag.Bool("regeocode", false, "re-geocode existing photos in the database (instead of ingesting -dir) and exit")
	flag.Parse()

	if *dsn == "" {
		log.Fatal("database connection string required: set ORBE_DATABASE_URL (or DATABASE_URL), or pass --database-url")
	}
	if !*regeocode && *dir == "" {
		log.Fatal("flag -dir is required (unless -regeocode)")
	}

	if err := os.MkdirAll(*imagesDir, 0750); err != nil {
		log.Fatalf("create images dir: %v", err)
	}

	database, err := db.Open(*dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer database.Close()

	store, err := storage.NewLocal(*imagesDir, *baseURL)
	if err != nil {
		log.Fatalf("create storage: %v", err)
	}

	// Online reverse geocoder for fine-grained place names (nil = country-level
	// place only). Country codes always come from the offline geocoder.
	var geocoder ingest.PlaceGeocoder
	if *geocode {
		geocoder = geo.NewOnlineGeocoder(geo.OnlineOptions{
			Endpoint:  *geocodeEndpoint,
			UserAgent: *geocodeUA,
			Lang:      *geocodeLang,
		})
		if *geocodeUA == "" && (*geocodeEndpoint == "" || *geocodeEndpoint == geo.DefaultNominatimEndpoint) {
			log.Println("warning: hitting public Nominatim with a generic User-Agent; set --geocode-user-agent " +
				"to an identifying value with a contact, as the Nominatim usage policy requires")
		}
	}

	if *regeocode {
		stats, err := ingest.RegeocodePlaces(context.Background(), database, geocoder)
		if err != nil {
			log.Fatalf("regeocode: %v", err)
		}
		log.Printf("regeocode: %s", stats)
		if !*geocode {
			log.Println("regeocode: online geocoding is disabled (-geocode=false); places stay at country level")
		} else if stats.OnlineErr > 0 && stats.Fine == 0 {
			log.Println("regeocode: every online lookup failed — check network/User-Agent and re-run -regeocode to backfill")
		}
		return
	}

	// Resolve the user to attribute photos to (album is shared, but each photo
	// records who added it).
	owner, _, err := db.EnsureUser(database, *user, *user, true)
	if err != nil {
		log.Fatalf("resolve user %q: %v", *user, err)
	}
	ownerID := owner.ID

	log.Printf("ingesting photos from %s (attributed to %q)", *dir, owner.Username)

	var ingested, skipped, errs int

	walkErr := filepath.WalkDir(*dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			log.Printf("walk error at %s: %v", path, walkErr)
			errs++
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !ingest.IsSupportedImage(path) {
			return nil
		}

		skip, _, err := ingest.ProcessFile(path, database, store, geocoder, &ownerID)
		if err != nil {
			log.Printf("error processing %s: %v", path, err)
			errs++
		} else if skip {
			log.Printf("skip %s (already ingested)", path)
			skipped++
		} else {
			log.Printf("ingested %s", filepath.Base(path))
			ingested++
		}
		return nil
	})
	if walkErr != nil {
		log.Fatalf("walk dir: %v", walkErr)
	}

	log.Printf("done: %d ingested, %d skipped, %d errors", ingested, skipped, errs)
}
