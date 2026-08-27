// Package db provides the PostgreSQL connection and schema-migration
// machinery shared by every postgres-backed store (internal/tenancy/postgres,
// internal/auth/postgres, internal/usage/postgres). It is the first package
// in cachegate to take an external dependency — the pgx driver — now
// tracked in go.mod; see CLAUDE.md and the product scope doc's Phase 1 plan for
// why that line gets crossed here and not earlier.
package db

import (
	"context"
	"database/sql"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Connect opens a connection pool to dsn (a standard PostgreSQL connection
// string, e.g. "postgres://user:pass@host:5432/dbname?sslmode=disable") and
// verifies it with a ping before returning.
func Connect(ctx context.Context, dsn string) (*sql.DB, error) {
	database, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if err := database.PingContext(ctx); err != nil {
		database.Close()
		return nil, err
	}
	return database, nil
}
