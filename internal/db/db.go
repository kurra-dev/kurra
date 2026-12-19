// Package db is the PostgreSQL connection and schema-migration machinery
// shared by every postgres-backed store. Connect returns a *bun.DB — see
// the architecture doc for why bun (github.com/uptrace/bun) and its own
// pgdriver, not pgx, for everything except internal/jobqueue (see
// ConnectPGX's doc).
package db

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

// Defaults of the request pool's limits.
//
// The cap is generous on purpose: a few transactions (a hosted publish or
// purge checking or deleting objects, whose tenant bucket lookup can miss
// its cache) take a second connection while holding one, so a cap near the
// number of such requests in flight could leave them all waiting on each
// other. Idle connections are kept up to the cap so a burst reuses them
// instead of opening and closing connections, and dropped after
// DefaultConnMaxIdleTime unused.
const (
	DefaultMaxOpenConns    = 64
	DefaultMaxIdleConns    = 64
	DefaultConnMaxIdleTime = 5 * time.Minute
)

// PoolConfig bounds the request pool. A zero field takes its default.
type PoolConfig struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxIdleTime time.Duration
}

// Connect opens a connection pool to dsn (a standard PostgreSQL connection
// string, e.g. "postgres://user:pass@host:5432/dbname?sslmode=disable") with
// the default limits, and verifies it's reachable before returning with a
// trivial query.
func Connect(ctx context.Context, dsn string) (*bun.DB, error) {
	return ConnectPool(ctx, dsn, PoolConfig{})
}

// ConnectPool is Connect with the pool's limits set by pool.
func ConnectPool(ctx context.Context, dsn string, pool PoolConfig) (*bun.DB, error) {
	database, err := connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	maxOpen := cmp.Or(pool.MaxOpenConns, DefaultMaxOpenConns)
	database.SetMaxOpenConns(maxOpen)
	database.SetMaxIdleConns(min(cmp.Or(pool.MaxIdleConns, DefaultMaxIdleConns), maxOpen))
	database.SetConnMaxIdleTime(cmp.Or(pool.ConnMaxIdleTime, DefaultConnMaxIdleTime))
	return database, nil
}

// errInvalidDSN stands in for the drivers' own parse errors, which quote the
// URL and with it the password.
var errInvalidDSN = errors.New("the database URL is not a valid postgres:// URL (not shown, since it can hold a password); special characters in the user name and password must be percent-encoded")

// CheckDSN reports whether dsn can be used, without connecting. Its error
// never holds any part of dsn.
func CheckDSN(dsn string) error {
	_, err := newConnector(dsn)
	return err
}

// newConnector turns pgdriver's panic on a bad dsn into an error.
func newConnector(dsn string, opts ...pgdriver.Option) (c *pgdriver.Connector, err error) {
	defer func() {
		if r := recover(); r != nil {
			c, err = nil, errInvalidDSN
			var file *fs.PathError // an unreadable sslrootcert
			if cause, ok := r.(error); ok && errors.As(cause, &file) {
				err = fmt.Errorf("the database URL names a file that cannot be read: %w", file)
			}
		}
	}()
	return pgdriver.NewConnector(append([]pgdriver.Option{pgdriver.WithDSN(dsn)}, opts...)...), nil
}

func connect(ctx context.Context, dsn string, opts ...pgdriver.Option) (*bun.DB, error) {
	connector, err := newConnector(dsn, opts...)
	if err != nil {
		return nil, err
	}
	database := bun.NewDB(sql.OpenDB(connector), pgdialect.New())
	if _, err := database.ExecContext(ctx, "SELECT 1"); err != nil {
		_ = database.Close()
		return nil, err
	}
	return database, nil
}

// DefaultBoundedPoolSize is the connection cap of ConnectBounded's pool when
// the caller passes no size.
const DefaultBoundedPoolSize = 12

// boundedIOTimeout replaces pgdriver's 10s read and 5s write defaults on the
// bounded pool: a bulk upsert of a few thousand records legitimately takes
// longer than that on a small database, and the driver reports the wait as an
// i/o timeout and drops the connection.
const boundedIOTimeout = 5 * time.Minute

// ConnectBounded is Connect with a hard cap on open and idle connections, for
// background work that must not take connections from the request path's
// pool. maxConns <= 0 means DefaultBoundedPoolSize. Its read and write
// timeouts are long enough for bulk statements.
func ConnectBounded(ctx context.Context, dsn string, maxConns int) (*bun.DB, error) {
	if maxConns <= 0 {
		maxConns = DefaultBoundedPoolSize
	}
	database, err := connect(ctx, dsn,
		pgdriver.WithReadTimeout(boundedIOTimeout),
		pgdriver.WithWriteTimeout(boundedIOTimeout),
	)
	if err != nil {
		return nil, err
	}
	database.SetMaxOpenConns(maxConns)
	database.SetMaxIdleConns(maxConns)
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
	var invalid *pgconn.ParseConfigError
	if errors.As(err, &invalid) {
		return nil, errInvalidDSN
	}
	if err != nil {
		return nil, fmt.Errorf("db: build pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping pgx pool: %w", err)
	}
	return pool, nil
}
