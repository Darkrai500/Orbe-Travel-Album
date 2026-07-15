package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"orbe/internal/api"
	"orbe/internal/auth"
	"orbe/internal/db"
	"orbe/internal/geo"
	"orbe/internal/ingest"
	"orbe/internal/photosync"
	"orbe/internal/storage"
	"orbe/web"
)

// env returns the value of the environment variable key, or fallback if unset.
func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envBool returns the boolean value of the environment variable key, or
// fallback if unset/unparseable.
func envBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

func main() {
	dsn := flag.String("database-url", env("ORBE_DATABASE_URL", env("DATABASE_URL", "")),
		"PostgreSQL connection string (or set ORBE_DATABASE_URL / DATABASE_URL)")
	addr := flag.String("addr", env("ORBE_ADDR", ":8080"), "listen address")
	imagesDir := flag.String("images", env("ORBE_IMAGES_DIR", "./data/images"), "directory for derived images")
	baseURL := flag.String("base-url", env("ORBE_BASE_URL", "/images"), "URL prefix for image paths")
	publicURL := flag.String("public-url", env("ORBE_PUBLIC_URL", ""),
		"external base URL (e.g. https://orbe.example.com) used to build the Google Drive OAuth redirect; empty derives it from the request")
	secureCookies := flag.Bool("secure-cookies", envBool("ORBE_SECURE_COOKIES", false),
		"set the Secure flag on session cookies (enable in production behind TLS)")
	primaryUser := flag.String("primary-user", env("ORBE_PRIMARY_USER", "owner"), "username of the primary account, seeded on startup")
	primaryName := flag.String("primary-name", env("ORBE_PRIMARY_NAME", "Album Owner"), "display name of the primary account")
	syncInterval := flag.Duration("sync-interval", mustParseDuration(env("ORBE_SYNC_INTERVAL", "5m")), "how often to poll each connected Google Drive for new photos")
	geocode := flag.Bool("geocode", envBool("ORBE_GEOCODE", true), "resolve fine-grained place names via online reverse geocoding (Nominatim)")
	geocodeEndpoint := flag.String("geocode-endpoint", env("ORBE_GEOCODE_ENDPOINT", ""), "reverse-geocoding endpoint (default: public Nominatim)")
	geocodeUA := flag.String("geocode-user-agent", env("ORBE_GEOCODE_USER_AGENT", ""), "User-Agent for geocoding requests (Nominatim policy requires identifying your app/contact)")
	geocodeLang := flag.String("geocode-lang", env("ORBE_GEOCODE_LANG", "es"), "Accept-Language for place names")
	regeocode := flag.Bool("regeocode", false, "re-geocode all existing photos on startup (use once after changing geocoding), then continue serving")
	flag.Parse()

	if *dsn == "" {
		log.Fatal("database connection string required: set ORBE_DATABASE_URL (or DATABASE_URL), or pass --database-url")
	}

	if err := os.MkdirAll(*imagesDir, 0750); err != nil {
		log.Fatalf("create images dir: %v", err)
	}

	database, err := db.Open(*dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer database.Close()

	// Seed the primary account. The password is NULL until the first login sets
	// it (the setup step), so this is safe to run on every startup.
	primary, created, err := db.EnsureUser(database, *primaryUser, *primaryName, true)
	if err != nil {
		log.Fatalf("seed primary user: %v", err)
	}
	if created {
		log.Printf("seeded primary account %q (%s) — set the password on first login", primary.Username, primary.DisplayName)
	}

	// Best-effort housekeeping.
	if err := db.DeleteExpiredSessions(database); err != nil {
		log.Printf("prune sessions: %v", err)
	}

	store, err := storage.NewLocal(*imagesDir, *baseURL)
	if err != nil {
		log.Fatalf("create storage: %v", err)
	}

	// Online reverse geocoder for fine-grained place names. Country codes still
	// come from the offline point-in-polygon geocoder inside the pipeline, so a
	// nil geocoder (--geocode=false) just leaves place at the country name.
	var geocoder ingest.PlaceGeocoder
	if *geocode {
		geocoder = geo.NewOnlineGeocoder(geo.OnlineOptions{
			Endpoint:  *geocodeEndpoint,
			UserAgent: *geocodeUA,
			Lang:      *geocodeLang,
		})
		if *geocodeUA == "" && (*geocodeEndpoint == "" || *geocodeEndpoint == geo.DefaultNominatimEndpoint) {
			log.Println("warning: hitting public Nominatim with a generic User-Agent; set --geocode-user-agent " +
				"(or ORBE_GEOCODE_USER_AGENT) to an identifying value with a contact, as the Nominatim usage policy requires")
		}
	}

	if *regeocode {
		stats, err := ingest.RegeocodePlaces(context.Background(), database, geocoder)
		if err != nil {
			log.Fatalf("regeocode: %v", err)
		}
		log.Printf("regeocode: %s", stats)
		if !*geocode {
			log.Println("regeocode: online geocoding is disabled (--geocode=false); places stay at country level")
		} else if stats.OnlineErr > 0 && stats.Fine == 0 {
			log.Println("regeocode: every online lookup failed — check network/User-Agent and re-run --regeocode to backfill")
		}
	}

	hub := api.NewHub()

	// Per-user Drive sync: one loop per connected account. Newly-connected
	// accounts are picked up automatically (reconcile every sync interval, plus
	// an immediate trigger from the connect endpoint).
	events := make(chan *db.Photo, 64)
	syncMgr := photosync.NewManager(database, store, *syncInterval, events, geocoder)
	syncMgr.Start(context.Background())
	go func() {
		for photo := range events {
			hub.Publish(photo)
		}
	}()
	log.Printf("drive sync manager started (interval=%s) — connect a Drive from the app to begin syncing", *syncInterval)

	handler := api.New(api.Config{
		DB:        database,
		Hub:       hub,
		Auth:      auth.New(database, *secureCookies),
		Drive:     syncMgr,
		WebFS:     web.FS,
		ImagesDir: *imagesDir,
		PublicURL: *publicURL,
		Secure:    *secureCookies,
	})

	log.Printf("orbe server listening on %s", *addr)
	if err := http.ListenAndServe(*addr, handler); err != nil {
		log.Fatalf("server: %v", err)
	}
}

func mustParseDuration(s string) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil {
		log.Fatalf("invalid duration %q: %v", s, err)
	}
	return d
}
