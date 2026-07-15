// Package auth provides password hashing, opaque cookie-based sessions, and
// HTTP middleware for the Orbe API. Sessions are stored server-side in
// PostgreSQL (db.sessions); the cookie carries only a random token, so logout
// and revocation are immediate. The album is shared across users, so middleware
// only gates access — it does not scope queries per user.
package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"

	"orbe/internal/db"
)

// CookieName is the session cookie name.
const CookieName = "orbe_session"

// DefaultSessionTTL is how long a session stays valid.
const DefaultSessionTTL = 30 * 24 * time.Hour

// Auth wires sessions to the database and carries cookie policy.
type Auth struct {
	db     *sql.DB
	secure bool // set the Secure cookie flag (production, behind TLS)
	ttl    time.Duration
}

// New builds an Auth. secure should be true in production (HTTPS).
func New(database *sql.DB, secure bool) *Auth {
	return &Auth{db: database, secure: secure, ttl: DefaultSessionTTL}
}

// HashPassword returns a bcrypt hash for the plaintext password.
func HashPassword(plaintext string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plaintext), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(b), nil
}

// CheckPassword reports whether plaintext matches the stored bcrypt hash.
func CheckPassword(hash, plaintext string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plaintext)) == nil
}

// newToken returns a URL-safe random 256-bit session token.
func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// StartSession creates a session for user and writes the session cookie.
func (a *Auth) StartSession(w http.ResponseWriter, user *db.User) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	expires := time.Now().Add(a.ttl)
	if err := db.CreateSession(a.db, token, user.ID, expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(a.ttl.Seconds()),
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// EndSession deletes the request's session (if any) and clears the cookie.
func (a *Auth) EndSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		_ = db.DeleteSession(a.db, c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// CurrentUser returns the authenticated user for the request, or nil if there
// is no valid session.
func (a *Auth) CurrentUser(r *http.Request) (*db.User, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	return db.GetSessionUser(a.db, c.Value)
}

// --- request context ---

type ctxKey struct{}

// WithUser stores the user on the context.
func WithUser(ctx context.Context, u *db.User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// UserFrom returns the authenticated user previously injected by Require.
func UserFrom(ctx context.Context) (*db.User, bool) {
	u, ok := ctx.Value(ctxKey{}).(*db.User)
	return u, ok && u != nil
}

// Require wraps a handler so it only runs for authenticated requests, injecting
// the user into the request context. Unauthenticated requests get 401 + JSON.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := a.CurrentUser(r)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "auth lookup failed"})
			return
		}
		if user == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), user)))
	})
}

// RequireFunc is the http.HandlerFunc form of Require.
func (a *Auth) RequireFunc(next http.HandlerFunc) http.Handler {
	return a.Require(next)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
