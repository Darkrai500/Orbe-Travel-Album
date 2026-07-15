package api

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"strings"

	"orbe/internal/auth"
)

// DriveSyncer kicks an immediate Drive sync for a user (after they connect).
// It is an interface so the api package stays free of the cgo image pipeline
// pulled in by photosync; *photosync.Manager satisfies it.
type DriveSyncer interface {
	TriggerUser(userID int64)
}

// Server holds shared dependencies for all HTTP handlers.
type Server struct {
	db        *sql.DB
	hub       *Hub
	auth      *auth.Auth
	drive     DriveSyncer // may be nil if Drive sync is disabled
	publicURL string      // external base URL for OAuth redirects ("" = derive from request)
	secure    bool        // Secure cookie flag
}

// Config wires the API handler tree.
type Config struct {
	DB        *sql.DB
	Hub       *Hub        // may be nil if SSE is not needed
	Auth      *auth.Auth  // required
	Drive     DriveSyncer // may be nil
	WebFS     fs.FS       // may be nil if the frontend is not served
	ImagesDir string      // local directory of derived images served at /images (auth-gated)
	PublicURL string      // ORBE_PUBLIC_URL; "" derives from the request
	Secure    bool        // Secure cookies (production behind TLS)
}

// New builds the HTTP handler tree.
//
// Public routes: the frontend shell (login page lives here) and the auth
// endpoints needed before login. Everything else — the album data, the image
// files, the per-user Drive endpoints — is gated behind a session.
func New(cfg Config) http.Handler {
	s := &Server{
		db:        cfg.DB,
		hub:       cfg.Hub,
		auth:      cfg.Auth,
		drive:     cfg.Drive,
		publicURL: cfg.PublicURL,
		secure:    cfg.Secure,
	}

	mux := http.NewServeMux()

	// --- public (pre-auth) ---
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)

	// --- protected (session required) ---
	mux.Handle("GET /api/auth/me", s.protected(s.handleMe))
	mux.Handle("GET /trips", s.protected(s.handleListTrips))
	mux.Handle("GET /photos", s.protected(s.handleListPhotos))
	mux.Handle("PATCH /photos/{id}", s.protected(s.handlePatchPhoto))
	mux.Handle("GET /events", s.protected(s.handleEvents))

	mux.Handle("GET /api/drive/status", s.protected(s.handleDriveStatus))
	mux.Handle("POST /api/drive/credentials", s.protected(s.handleDriveCredentials))
	mux.Handle("GET /api/drive/connect", s.protected(s.handleDriveConnect))
	mux.Handle("GET /api/drive/oauth/callback", s.protected(s.handleDriveCallback))
	mux.Handle("POST /api/drive/disconnect", s.protected(s.handleDriveDisconnect))

	// Derived image files — private, so they sit behind the session too.
	if cfg.ImagesDir != "" {
		images := http.StripPrefix("/images/", http.FileServer(http.Dir(cfg.ImagesDir)))
		mux.Handle("GET /images/", s.protected(images.ServeHTTP))
	}

	// --- frontend shell (public; the login screen lives here) ---
	if cfg.WebFS != nil {
		mux.Handle("GET /", http.FileServer(http.FS(cfg.WebFS)))
	}

	return corsCredentialed(mux)
}

// protected wraps a handler so it requires a valid session.
func (s *Server) protected(h http.HandlerFunc) http.Handler {
	return s.auth.Require(h)
}

// corsCredentialed enables credentialed cross-origin requests from localhost
// dev origins only (a separately-served frontend during development). In
// production the frontend is embedded and same-origin, so no CORS applies. We
// never use "*" with credentials.
func corsCredentialed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && isLocalOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalOrigin(origin string) bool {
	return strings.Contains(origin, "localhost") || strings.Contains(origin, "127.0.0.1")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("api: encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
