// Package dbtest provides a throwaway PostgreSQL database for integration tests.
//
// Each Open creates an isolated schema and applies the migrations into it, so
// tests — even across packages running in parallel — never see each other's
// rows. The schema is dropped on test cleanup. Tests skip automatically when no
// test database is configured via ORBE_TEST_DATABASE_URL (or ORBE_DATABASE_URL),
// so `go test ./...` stays green without a database.
package dbtest

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"

	"orbe/internal/db"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func baseDSN() string {
	if v := os.Getenv("ORBE_TEST_DATABASE_URL"); v != "" {
		return v
	}
	return os.Getenv("ORBE_DATABASE_URL")
}

// Open returns a migrated database scoped to a fresh, isolated schema, or skips
// the test if no test database is configured.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	base := baseDSN()
	if base == "" {
		t.Skip("no test database: set ORBE_TEST_DATABASE_URL (or ORBE_DATABASE_URL) to a PostgreSQL DSN")
	}

	schema := "orbe_test_" + randHex()

	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("dbtest: open admin connection: %v", err)
	}
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		admin.Close()
		t.Fatalf("dbtest: create schema: %v", err)
	}
	admin.Close()

	testDSN, err := withSearchPath(base, schema)
	if err != nil {
		dropSchema(base, schema)
		t.Fatalf("dbtest: %v", err)
	}

	database, err := db.Open(testDSN)
	if err != nil {
		dropSchema(base, schema)
		t.Fatalf("dbtest: open: %v", err)
	}

	t.Cleanup(func() {
		database.Close()
		dropSchema(base, schema)
	})
	return database
}

func dropSchema(base, schema string) {
	admin, err := sql.Open("pgx", base)
	if err != nil {
		return
	}
	defer admin.Close()
	_, _ = admin.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE")
}

// withSearchPath rewrites the DSN so connections default to schema (via the
// libpq "options" runtime parameter), making unqualified DDL/queries land there.
func withSearchPath(base, schema string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse dsn: %w", err)
	}
	q := u.Query()
	q.Set("options", "-c search_path="+schema)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func randHex() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
