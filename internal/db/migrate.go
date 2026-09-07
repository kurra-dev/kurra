package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Migrations is kurra's full migration set, discovered from the SQL
// files embedded above. Shared by Migrate (server startup) and cmd/migrate
// (the CLI), so both always see the exact same set.
var Migrations = migrate.NewMigrations()

func init() {
	sub, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		panic(err)
	}
	if err := Migrations.Discover(sub); err != nil {
		panic(err)
	}
}

// RegisterMigrations merges an externally-supplied migration set (e.g.
// enterprise/db's) into Migrations, so Migrate/Rollback/Status pick it up
// alongside kurra's own. Called from cmd/kurra's enterprise build-tag
// hook, before Migrate runs — see the architecture doc's "Extending
// kurra" section. Enterprise migrations can't just live under
// migrations/ above: they're embedded from enterprise/db, and go:embed
// can't reach outside the directory tree that declares it. A nil extra
// is a no-op, so OSS can call this unconditionally with no enterprise/
// checked out.
func RegisterMigrations(extra *migrate.Migrations) {
	if extra == nil {
		return
	}
	for _, m := range extra.Sorted() {
		Migrations.Add(m)
	}
}

// lockWaitTimeout bounds how long Migrate waits to acquire the migration
// lock before giving up — see the architecture doc for what happens if an
// instance crashes while holding it.
const lockWaitTimeout = 2 * time.Minute

// Migrate applies pending migrations under bun's own migration lock, so
// concurrent instances of a highly-available deployment serialize rather
// than race to apply the same schema change. See the architecture doc.
func Migrate(ctx context.Context, database *bun.DB) error {
	ctx, cancel := context.WithTimeout(ctx, lockWaitTimeout)
	defer cancel()

	migrator := migrate.NewMigrator(database, Migrations, migrate.WithMarkAppliedOnSuccess(true))

	if err := initWithRetry(ctx, migrator); err != nil {
		return fmt.Errorf("db: init migrator: %w", err)
	}

	if err := lockWithRetry(ctx, migrator); err != nil {
		return err
	}
	defer func() { _ = migrator.Unlock(ctx) }()

	if _, err := migrator.Migrate(ctx); err != nil {
		return fmt.Errorf("db: apply migrations: %w", err)
	}
	return nil
}

// initWithRetry retries Init a few times. Init runs "CREATE TABLE ... IF
// NOT EXISTS" for bun's own tracking tables, and there's no lock to
// serialize it with yet — the locks table is one of the things it creates.
// Under a genuine race (several instances starting at once), Postgres can
// still raise a duplicate-object error between IF NOT EXISTS's existence
// check and the create; a short retry clears up as soon as the winning
// attempt finishes, since the objects then really do exist.
func initWithRetry(ctx context.Context, migrator *migrate.Migrator) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if err = migrator.Init(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return err
}

// lockWithRetry retries Lock (an INSERT into bun_migration_locks that fails
// on conflict) until it succeeds or ctx is done — another instance may
// currently hold it.
func lockWithRetry(ctx context.Context, migrator *migrate.Migrator) error {
	for {
		if err := migrator.Lock(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("db: acquire migration lock: %w", ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

// Rollback rolls back the last applied migration group, under the same
// lock as Migrate. Used by cmd/migrate, not by the server.
func Rollback(ctx context.Context, database *bun.DB) error {
	ctx, cancel := context.WithTimeout(ctx, lockWaitTimeout)
	defer cancel()

	migrator := migrate.NewMigrator(database, Migrations, migrate.WithMarkAppliedOnSuccess(true))

	if err := initWithRetry(ctx, migrator); err != nil {
		return fmt.Errorf("db: init migrator: %w", err)
	}

	if err := lockWithRetry(ctx, migrator); err != nil {
		return err
	}
	defer func() { _ = migrator.Unlock(ctx) }()

	if _, err := migrator.Rollback(ctx); err != nil {
		return fmt.Errorf("db: rollback migration: %w", err)
	}
	return nil
}

// Status returns every migration with its applied/pending state.
func Status(ctx context.Context, database *bun.DB) (migrate.MigrationSlice, error) {
	migrator := migrate.NewMigrator(database, Migrations)
	if err := initWithRetry(ctx, migrator); err != nil {
		return nil, fmt.Errorf("db: init migrator: %w", err)
	}
	return migrator.MigrationsWithStatus(ctx)
}
