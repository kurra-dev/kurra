// Package db is the PostgreSQL connection and schema-migration machinery
// shared by every postgres-backed store. Connect returns a *bun.DB — see
// the architecture doc for why bun (github.com/uptrace/bun) and its own
// pgdriver, not pgx.
package db

import (
	"context"
	"database/sql"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

// Connect opens a connection pool to dsn (a standard PostgreSQL connection
// string, e.g. "postgres://user:pass@host:5432/dbname?sslmode=disable") and
// verifies it's reachable before returning. bun.DB has no PingContext, so a
// trivial query stands in for one.
func Connect(ctx context.Context, dsn string) (*bun.DB, error) {
	sqldb := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn)))
	database := bun.NewDB(sqldb, pgdialect.New())
	if _, err := database.ExecContext(ctx, "SELECT 1"); err != nil {
		_ = database.Close()
		return nil, err
	}
	return database, nil
}
