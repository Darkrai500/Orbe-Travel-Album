package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Open connects to the PostgreSQL database at dsn, configures the connection
// pool, waits for the server to accept connections, and applies any pending
// migrations.
//
// dsn is a libpq/pgx connection string, e.g.
// "postgres://orbe:orbe@db:5432/orbe?sslmode=disable".
func Open(dsn string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	// Simple protocol: lets us run multi-statement migration files in a single
	// Exec and avoids server-side prepared statements, which keeps us compatible
	// with transaction-pooling proxies (pgbouncer) if we ever add one. The query
	// volume of a two-person photo album makes the small overhead irrelevant.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	db := sql.OpenDB(stdlib.GetConnector(*cfg))

	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(time.Hour)
	db.SetConnMaxIdleTime(5 * time.Minute)

	if err := waitForDB(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect: %w", err)
	}

	if err := applyMigrations(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}

	return db, nil
}

// waitForDB pings the database, retrying for a short window so the server can
// start in parallel (e.g. a freshly-booted Postgres container that has not yet
// finished accepting connections despite a passing healthcheck).
func waitForDB(db *sql.DB) error {
	var lastErr error
	for i := 0; i < 30; i++ {
		if err := db.Ping(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(time.Second)
	}
	return lastErr
}

func applyMigrations(db *sql.DB) error {
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS _migrations (
			name       text PRIMARY KEY,
			applied_at text NOT NULL
		)
	`); err != nil {
		return err
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}

	for _, e := range entries {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM _migrations WHERE name = $1`, e.Name()).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			continue
		}

		data, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}

		if _, err := db.Exec(string(data)); err != nil {
			return fmt.Errorf("apply %s: %w", e.Name(), err)
		}

		if _, err := db.Exec(
			`INSERT INTO _migrations (name, applied_at)
			 VALUES ($1, to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'))`,
			e.Name(),
		); err != nil {
			return err
		}
	}
	return nil
}
