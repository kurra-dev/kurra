// Package db is the PostgreSQL connection and schema-migration machinery
// shared by every postgres-backed store. Connect returns a *bun.DB — see
// the architecture doc for why bun (github.com/uptrace/bun) and its own
// pgdriver, not pgx, for everything except internal/jobqueue (see
// ConnectPGX's doc).
package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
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

// ConnectPGX opens a second, dedicated pgx connection pool to the same dsn
// Connect takes — used only by internal/jobqueue (River). River's own
// queries are hand-written SQL shipped inside the riverdatabasesql driver
// module, and at least one of them (LeaderAttemptElect, the leader-election
// lease insert) embeds a mid-query `--` comment containing an apostrophe.
// bun's pgdriver formats query args client-side with a parser that doesn't
// understand `--` comments at all: it treats that stray `'` as the start of
// a real string literal, has no closing quote to find, and silently
// swallows the rest of the query — including a later `$2`/`$3` — into it
// unsubstituted, which Postgres then rejects with "there is no parameter
// $2" (SQLSTATE 42P02). Confirmed empirically (not from reading a bug
// report): patched a scratch copy of pgdriver to print its post-
// substitution query and watched the leftover `$2`/`$3` reach the wire.
// riverpgxv5's pgx-based driver never does client-side arg substitution —
// pgx uses Postgres's real extended query protocol, so a stray `'` inside a
// `--` comment is exactly as harmless to it as it is to psql. This is why
// River gets its own pool instead of reusing Connect's *bun.DB: pgx and
// pgdriver can't share one connection.
func ConnectPGX(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("db: build pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping pgx pool: %w", err)
	}
	return pool, nil
}
