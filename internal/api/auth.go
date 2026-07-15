package api

import (
	"encoding/json"
	"log"
	"net/http"

	"orbe/internal/auth"
	"orbe/internal/db"
)

// minPasswordLen is the minimum length enforced when a user sets their password.
const minPasswordLen = 8

// statusResponse is the payload of GET /api/auth/status. It is intentionally
// callable without a session so the frontend can decide what to render before
// the user logs in.
type statusResponse struct {
	Authenticated bool             `json:"authenticated"`
	User          *db.User         `json:"user"`
	Users         []db.UserSummary `json:"users"`
}

// handleAuthStatus reports whether the request is authenticated and lists the
// accounts (password-free) so the login screen can show a picker and choose
// between setup ("create your password") and login ("enter your password").
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	resp := statusResponse{}

	user, err := s.auth.CurrentUser(r)
	if err != nil {
		log.Printf("auth status: %v", err)
		writeError(w, http.StatusInternalServerError, "auth lookup failed")
		return
	}
	if user != nil {
		resp.Authenticated = true
		resp.User = user
	}

	users, err := db.ListUserSummaries(s.db)
	if err != nil {
		log.Printf("auth status: list users: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to list users")
		return
	}
	resp.Users = users

	writeJSON(w, http.StatusOK, resp)
}

// credentials is the shared body for login and setup. Either username or
// user_id identifies the account.
type credentials struct {
	Username string `json:"username"`
	UserID   *int64 `json:"user_id"`
	Password string `json:"password"`
}

func (s *Server) lookupUser(c credentials) (*db.User, error) {
	if c.UserID != nil {
		return db.GetUserByID(s.db, *c.UserID)
	}
	return db.GetUserByUsername(s.db, c.Username)
}

// handleLogin verifies an existing password and starts a session.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	user, err := s.lookupUser(c)
	if err != nil {
		log.Printf("login: lookup: %v", err)
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	// Same generic response whether the user is missing or the password is wrong,
	// to avoid confirming which usernames exist beyond the (private) picker list.
	if user == nil || !user.HasPassword() {
		if user != nil && !user.HasPassword() {
			writeError(w, http.StatusConflict, "setup_required")
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if !auth.CheckPassword(*user.PasswordHash, c.Password) {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if err := s.auth.StartSession(w, user); err != nil {
		log.Printf("login: session: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to start session")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

// handleSetup sets the password for an account that has none yet (first login),
// then logs the user in. It only works while password_hash is NULL, so it can
// be called exactly once per seeded account.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(c.Password) < minPasswordLen {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}

	user, err := s.lookupUser(c)
	if err != nil {
		log.Printf("setup: lookup: %v", err)
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	if user == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if user.HasPassword() {
		// Already set up — must use the login flow.
		writeError(w, http.StatusConflict, "already_set_up")
		return
	}

	hash, err := auth.HashPassword(c.Password)
	if err != nil {
		log.Printf("setup: hash: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to set password")
		return
	}
	if err := db.SetPasswordHash(s.db, user.ID, hash); err != nil {
		log.Printf("setup: store: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to set password")
		return
	}
	user.PasswordHash = &hash

	if err := s.auth.StartSession(w, user); err != nil {
		log.Printf("setup: session: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to start session")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

// handleLogout ends the session.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.EndSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleMe returns the authenticated user (wrapped by Require).
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())
	writeJSON(w, http.StatusOK, user)
}
