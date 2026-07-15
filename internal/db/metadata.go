package db

import (
	"database/sql"
	"fmt"
)

// GetMeta returns the value for key, or "" if the key is not set.
func GetMeta(database *sql.DB, key string) (string, error) {
	var value string
	err := database.QueryRow(`SELECT value FROM metadata WHERE key = $1`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get meta %q: %w", key, err)
	}
	return value, nil
}

// SetMeta inserts or replaces the value for key.
func SetMeta(database *sql.DB, key, value string) error {
	_, err := database.Exec(
		`INSERT INTO metadata (key, value) VALUES ($1, $2)
		 ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("set meta %q: %w", key, err)
	}
	return nil
}
