package db

import (
	"database/sql"
	"fmt"
	"time"
)

// User is an account that can log in. The album is shared across all users;
// the account is the access gate and the authorship anchor (photos.added_by).
type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	IsAdmin     bool   `json:"is_admin"`
	CreatedAt   string `json:"created_at"`
	// PasswordHash is NULL until the user completes first-login setup. Never
	// serialized to JSON.
	PasswordHash *string `json:"-"`
}

// HasPassword reports whether the user has finished first-login setup.
func (u *User) HasPassword() bool { return u.PasswordHash != nil && *u.PasswordHash != "" }

// UserSummary is the minimal, password-free view exposed pre-authentication so
// the login screen can render a user picker and decide between "create your
// password" (setup) and "enter your password" (login).
type UserSummary struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	NeedsSetup  bool   `json:"needs_setup"`
}

const userColumns = `id, username, display_name, password_hash, is_admin, created_at`

// userColumnsU is userColumns alias-qualified for the sessions JOIN.
const userColumnsU = `u.id, u.username, u.display_name, u.password_hash, u.is_admin, u.created_at`

func scanUser(s rowScanner) (*User, error) {
	var u User
	var hash sql.NullString
	if err := s.Scan(&u.ID, &u.Username, &u.DisplayName, &hash, &u.IsAdmin, &u.CreatedAt); err != nil {
		return nil, err
	}
	if hash.Valid {
		u.PasswordHash = &hash.String
	}
	return &u, nil
}

// EnsureUser inserts the user if no account with that username exists, and
// returns the resulting user either way. created reports whether a new row was
// inserted. Used to seed the primary account on startup idempotently.
func EnsureUser(db *sql.DB, username, displayName string, isAdmin bool) (u *User, created bool, err error) {
	var id int64
	err = db.QueryRow(
		`INSERT INTO users (username, display_name, is_admin)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (username) DO NOTHING
		 RETURNING id`,
		username, displayName, isAdmin,
	).Scan(&id)
	switch {
	case err == nil:
		created = true
	case err == sql.ErrNoRows:
		// Already existed — fall through to fetch it.
	default:
		return nil, false, fmt.Errorf("ensure user %q: %w", username, err)
	}

	u, err = GetUserByUsername(db, username)
	if err != nil {
		return nil, false, err
	}
	if u == nil {
		return nil, false, fmt.Errorf("ensure user %q: not found after insert", username)
	}
	return u, created, nil
}

func GetUserByID(db *sql.DB, id int64) (*User, error) {
	u, err := scanUser(db.QueryRow(`SELECT `+userColumns+` FROM users WHERE id = $1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

func GetUserByUsername(db *sql.DB, username string) (*User, error) {
	u, err := scanUser(db.QueryRow(`SELECT `+userColumns+` FROM users WHERE username = $1`, username))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// ListUserSummaries returns the password-free user list for the login picker,
// ordered by id (seed order).
func ListUserSummaries(db *sql.DB) ([]UserSummary, error) {
	rows, err := db.Query(`SELECT id, username, display_name, (password_hash IS NULL) AS needs_setup
		FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	var out []UserSummary
	for rows.Next() {
		var s UserSummary
		if err := rows.Scan(&s.ID, &s.Username, &s.DisplayName, &s.NeedsSetup); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountUsers returns the number of accounts.
func CountUsers(db *sql.DB) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// SetPasswordHash stores a bcrypt hash for the user.
func SetPasswordHash(db *sql.DB, userID int64, hash string) error {
	_, err := db.Exec(`UPDATE users SET password_hash = $1 WHERE id = $2`, hash, userID)
	if err != nil {
		return fmt.Errorf("set password hash: %w", err)
	}
	return nil
}

// --- Sessions ---

// CreateSession stores an opaque session token for userID expiring at expiresAt.
func CreateSession(db *sql.DB, token string, userID int64, expiresAt time.Time) error {
	_, err := db.Exec(
		`INSERT INTO sessions (token, user_id, expires_at) VALUES ($1, $2, $3)`,
		token, userID, expiresAt,
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSessionUser returns the user owning a non-expired session token, or nil if
// the token is unknown or expired.
func GetSessionUser(db *sql.DB, token string) (*User, error) {
	u, err := scanUser(db.QueryRow(
		`SELECT `+userColumnsU+`
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token = $1 AND s.expires_at > now()`,
		token,
	))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// DeleteSession removes a session token (logout). Idempotent.
func DeleteSession(db *sql.DB, token string) error {
	_, err := db.Exec(`DELETE FROM sessions WHERE token = $1`, token)
	return err
}

// DeleteExpiredSessions prunes expired session rows. Best-effort housekeeping.
func DeleteExpiredSessions(db *sql.DB) error {
	_, err := db.Exec(`DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}

// --- Drive accounts (per-user Google Drive connection) ---

// DriveAccount is one user's Google Drive connection state.
type DriveAccount struct {
	UserID          int64
	CredentialsJSON *string
	TokenJSON       *string
	FolderID        *string
	PageToken       string
	Enabled         bool
	LastSyncAt      *string
	LastError       *string
}

// Connected reports whether the account has everything needed to sync.
func (d *DriveAccount) Connected() bool {
	return d.Enabled && d.CredentialsJSON != nil && d.TokenJSON != nil && d.FolderID != nil && *d.FolderID != ""
}

func scanDriveAccount(s rowScanner) (*DriveAccount, error) {
	var d DriveAccount
	var creds, tok, folder, lastSync, lastErr sql.NullString
	if err := s.Scan(&d.UserID, &creds, &tok, &folder, &d.PageToken, &d.Enabled, &lastSync, &lastErr); err != nil {
		return nil, err
	}
	if creds.Valid {
		d.CredentialsJSON = &creds.String
	}
	if tok.Valid {
		d.TokenJSON = &tok.String
	}
	if folder.Valid {
		d.FolderID = &folder.String
	}
	if lastSync.Valid {
		d.LastSyncAt = &lastSync.String
	}
	if lastErr.Valid {
		d.LastError = &lastErr.String
	}
	return &d, nil
}

const driveColumns = `user_id, credentials_json, token_json, folder_id, page_token, enabled, last_sync_at, last_error`

// GetDriveAccount returns the user's Drive account, or nil if none exists yet.
func GetDriveAccount(db *sql.DB, userID int64) (*DriveAccount, error) {
	d, err := scanDriveAccount(db.QueryRow(`SELECT `+driveColumns+` FROM drive_accounts WHERE user_id = $1`, userID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return d, err
}

// ListEnabledDriveAccounts returns every Drive account that is ready to sync.
func ListEnabledDriveAccounts(db *sql.DB) ([]*DriveAccount, error) {
	rows, err := db.Query(`SELECT ` + driveColumns + ` FROM drive_accounts
		WHERE enabled = true AND credentials_json IS NOT NULL AND token_json IS NOT NULL
		  AND folder_id IS NOT NULL AND folder_id <> ''`)
	if err != nil {
		return nil, fmt.Errorf("list drive accounts: %w", err)
	}
	defer rows.Close()
	var out []*DriveAccount
	for rows.Next() {
		d, err := scanDriveAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetDriveCredentials stores (or replaces) the OAuth client secret JSON and the
// watched folder ID for a user. Does not enable syncing on its own — the token
// from the consent flow is still required.
func SetDriveCredentials(db *sql.DB, userID int64, credentialsJSON, folderID string) error {
	_, err := db.Exec(`
		INSERT INTO drive_accounts (user_id, credentials_json, folder_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE
		SET credentials_json = EXCLUDED.credentials_json, folder_id = EXCLUDED.folder_id`,
		userID, credentialsJSON, folderID,
	)
	if err != nil {
		return fmt.Errorf("set drive credentials: %w", err)
	}
	return nil
}

// SetDriveToken stores the OAuth token JSON obtained from the consent flow and
// enables the account.
func SetDriveToken(db *sql.DB, userID int64, tokenJSON string) error {
	_, err := db.Exec(`
		INSERT INTO drive_accounts (user_id, token_json, enabled)
		VALUES ($1, $2, true)
		ON CONFLICT (user_id) DO UPDATE
		SET token_json = EXCLUDED.token_json, enabled = true, last_error = NULL`,
		userID, tokenJSON,
	)
	if err != nil {
		return fmt.Errorf("set drive token: %w", err)
	}
	return nil
}

// UpsertDriveAccount writes a full Drive account row. Used by the SQLite import
// to seed the primary user's existing Drive connection.
func UpsertDriveAccount(db *sql.DB, d *DriveAccount) error {
	_, err := db.Exec(`
		INSERT INTO drive_accounts (user_id, credentials_json, token_json, folder_id, page_token, enabled)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE SET
			credentials_json = EXCLUDED.credentials_json,
			token_json       = EXCLUDED.token_json,
			folder_id        = EXCLUDED.folder_id,
			page_token       = EXCLUDED.page_token,
			enabled          = EXCLUDED.enabled`,
		d.UserID, d.CredentialsJSON, d.TokenJSON, d.FolderID, d.PageToken, d.Enabled,
	)
	if err != nil {
		return fmt.Errorf("upsert drive account: %w", err)
	}
	return nil
}

// SetDrivePageToken persists a user's incremental Drive Changes cursor.
func SetDrivePageToken(db *sql.DB, userID int64, pageToken string) error {
	_, err := db.Exec(`UPDATE drive_accounts SET page_token = $1 WHERE user_id = $2`, pageToken, userID)
	return err
}

// SetDriveSyncStatus records the outcome of a sync run. errMsg is "" on success.
func SetDriveSyncStatus(db *sql.DB, userID int64, errMsg string) error {
	var ep *string
	if errMsg != "" {
		ep = &errMsg
	}
	_, err := db.Exec(`UPDATE drive_accounts
		SET last_sync_at = to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), last_error = $1
		WHERE user_id = $2`, ep, userID)
	return err
}

// SetDriveEnabled toggles whether a user's Drive account participates in syncing.
func SetDriveEnabled(db *sql.DB, userID int64, enabled bool) error {
	_, err := db.Exec(`UPDATE drive_accounts SET enabled = $1 WHERE user_id = $2`, enabled, userID)
	return err
}
