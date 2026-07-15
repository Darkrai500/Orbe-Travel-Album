package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"

	"orbe/internal/auth"
	"orbe/internal/db"
	"orbe/internal/drive"
)

const driveStateCookie = "orbe_drive_state"

// driveStatusResponse describes the current user's Google Drive connection.
type driveStatusResponse struct {
	Connected      bool    `json:"connected"`
	Enabled        bool    `json:"enabled"`
	HasCredentials bool    `json:"has_credentials"`
	FolderID       *string `json:"folder_id"`
	LastSyncAt     *string `json:"last_sync_at"`
	LastError      *string `json:"last_error"`
}

func (s *Server) handleDriveStatus(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())
	acc, err := db.GetDriveAccount(s.db, user.ID)
	if err != nil {
		log.Printf("drive status: %v", err)
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	resp := driveStatusResponse{}
	if acc != nil {
		resp.Connected = acc.Connected()
		resp.Enabled = acc.Enabled
		resp.HasCredentials = acc.CredentialsJSON != nil
		resp.FolderID = acc.FolderID
		resp.LastSyncAt = acc.LastSyncAt
		resp.LastError = acc.LastError
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleDriveCredentials stores the user's OAuth client_secret JSON and the
// folder ID to watch. Accepts either multipart/form-data (file field
// "credentials" + form field "folder_id") or application/json
// ({credentials_json: string|object, folder_id}). It does not connect on its
// own — the OAuth consent flow (GET /api/drive/connect) is still required.
func (s *Server) handleDriveCredentials(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())

	credsJSON, folderID, err := parseDriveCredentials(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(folderID) == "" {
		writeError(w, http.StatusBadRequest, "folder_id is required")
		return
	}
	// Validate the credentials parse as a Google OAuth client config before we
	// store them, so the user finds out now rather than at connect time.
	if _, err := drive.ConfigFromJSON(credsJSON, ""); err != nil {
		writeError(w, http.StatusBadRequest, "invalid Google OAuth client JSON")
		return
	}

	if err := db.SetDriveCredentials(s.db, user.ID, string(credsJSON), strings.TrimSpace(folderID)); err != nil {
		log.Printf("drive credentials: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to store credentials")
		return
	}
	s.handleDriveStatus(w, r)
}

// handleDriveConnect starts the OAuth consent flow: it builds the Google
// authorization URL from the user's stored credentials and redirects there,
// setting a CSRF state cookie verified on the callback.
//
// This endpoint is reached by top-level browser navigation (a link, not
// fetch), so errors redirect back into the app with a ?drive= code the
// frontend turns into a toast — a JSON body here would render as a bare
// error page.
func (s *Server) handleDriveConnect(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())
	acc, err := db.GetDriveAccount(s.db, user.ID)
	if err != nil {
		log.Printf("drive connect: %v", err)
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}
	if acc == nil || acc.CredentialsJSON == nil {
		http.Redirect(w, r, "/?drive=nocreds", http.StatusFound)
		return
	}

	redirectURL := s.publicBaseURL(r) + "/api/drive/oauth/callback"
	cfg, err := drive.ConfigFromJSON([]byte(*acc.CredentialsJSON), redirectURL)
	if err != nil {
		http.Redirect(w, r, "/?drive=badcreds", http.StatusFound)
		return
	}

	state, err := randomToken()
	if err != nil {
		log.Printf("drive connect: state token: %v", err)
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     driveStateCookie,
		Value:    state,
		Path:     "/api/drive",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, drive.AuthCodeURL(cfg, state), http.StatusFound)
}

// handleDriveCallback completes the OAuth flow: it verifies the CSRF state,
// exchanges the code for a token, stores it, kicks an immediate sync, and
// redirects back to the app.
func (s *Server) handleDriveCallback(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())

	if errParam := r.URL.Query().Get("error"); errParam != "" {
		http.Redirect(w, r, "/?drive=denied", http.StatusFound)
		return
	}

	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie(driveStateCookie)
	if err != nil || cookie.Value == "" || state == "" || cookie.Value != state {
		log.Printf("drive callback: invalid oauth state (user %d)", user.ID)
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}
	// Clear the state cookie.
	http.SetCookie(w, &http.Cookie{Name: driveStateCookie, Path: "/api/drive", MaxAge: -1, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode})

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}

	acc, err := db.GetDriveAccount(s.db, user.ID)
	if err != nil || acc == nil || acc.CredentialsJSON == nil {
		http.Redirect(w, r, "/?drive=nocreds", http.StatusFound)
		return
	}

	redirectURL := s.publicBaseURL(r) + "/api/drive/oauth/callback"
	cfg, err := drive.ConfigFromJSON([]byte(*acc.CredentialsJSON), redirectURL)
	if err != nil {
		http.Redirect(w, r, "/?drive=badcreds", http.StatusFound)
		return
	}

	tok, err := drive.Exchange(r.Context(), cfg, code)
	if err != nil {
		log.Printf("drive callback: exchange: %v", err)
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}
	tokenJSON, err := drive.MarshalToken(tok)
	if err != nil {
		log.Printf("drive callback: marshal token: %v", err)
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}
	if err := db.SetDriveToken(s.db, user.ID, tokenJSON); err != nil {
		log.Printf("drive callback: store token: %v", err)
		http.Redirect(w, r, "/?drive=error", http.StatusFound)
		return
	}

	if s.drive != nil {
		s.drive.TriggerUser(user.ID)
	}
	http.Redirect(w, r, "/?drive=connected", http.StatusFound)
}

// handleDriveDisconnect disables (but keeps) the user's Drive connection.
func (s *Server) handleDriveDisconnect(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())
	if err := db.SetDriveEnabled(s.db, user.ID, false); err != nil {
		log.Printf("drive disconnect: %v", err)
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// parseDriveCredentials extracts the credentials JSON bytes and folder ID from
// either a multipart upload or a JSON body.
func parseDriveCredentials(r *http.Request) (creds []byte, folderID string, err error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(2 << 20); err != nil {
			return nil, "", errBadRequest("could not parse upload")
		}
		folderID = r.FormValue("folder_id")
		file, _, err := r.FormFile("credentials")
		if err != nil {
			return nil, "", errBadRequest("missing credentials file")
		}
		defer file.Close()
		b, err := io.ReadAll(io.LimitReader(file, 2<<20))
		if err != nil {
			return nil, "", errBadRequest("could not read credentials file")
		}
		return b, folderID, nil
	}

	// JSON body: credentials_json may be a string (the file contents) or the
	// client_secret object itself.
	var body struct {
		CredentialsJSON json.RawMessage `json:"credentials_json"`
		FolderID        string          `json:"folder_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil {
		return nil, "", errBadRequest("invalid JSON body")
	}
	raw := strings.TrimSpace(string(body.CredentialsJSON))
	if raw == "" {
		return nil, "", errBadRequest("credentials_json is required")
	}
	if raw[0] == '"' {
		var asString string
		if err := json.Unmarshal(body.CredentialsJSON, &asString); err != nil {
			return nil, "", errBadRequest("invalid credentials_json string")
		}
		return []byte(asString), body.FolderID, nil
	}
	return []byte(raw), body.FolderID, nil
}

// publicBaseURL returns the externally reachable base URL (scheme://host) used
// to build the OAuth redirect URI. ORBE_PUBLIC_URL overrides request-derived
// detection (needed behind a reverse proxy).
func (s *Server) publicBaseURL(r *http.Request) string {
	if s.publicURL != "" {
		return strings.TrimRight(s.publicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type badRequestError string

func (e badRequestError) Error() string { return string(e) }
func errBadRequest(msg string) error    { return badRequestError(msg) }
