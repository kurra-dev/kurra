// Package jobqueue is kurra's Postgres-backed background job queue,
// wrapping River (github.com/riverqueue/river) rather than hand-rolling
// one — unlike cache.Gateway's inflight/upstreamLimiter, work queued here
// needs to survive a restart and be safe across multiple kurra instances,
// which is exactly what River's claim-via-FOR-UPDATE-SKIP-LOCKED design
// gives for free. See the SBOM design for the evaluation against
// hand-rolling and against gue/pgmq/a Redis-backed queue.
//
// Deliberately OSS-core, not enterprise-gated: it's generic and
// kind-keyed, with no knowledge of what job kinds actually get
// registered. enterprise/sbom is its first real consumer, but
// the product scope doc's Phase 2 (async vulnerability scanning) will want the
// same primitive later.
package jobqueue

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/rivermigrate"
)

// migrationLockKey is the pg_advisory_lock key rivermigrate's own
// migration run is wrapped in, so concurrent kurra instances starting up
// at once serialize their River schema migration instead of racing —
// River's docs recommend exactly this. A fixed, arbitrary int64, kurra's
// own reserved key: unrelated to (and can't collide with) bun's own
// migration lock, which is a row in bun_migration_locks, not a Postgres
// advisory lock at all — see internal/db.Migrate.
const migrationLockKey = 0x6b757272615f6a71 // "kurra_jq" in ASCII, as a lock key rather than a meaningful value

// Migrate applies River's own schema (river_job, river_leader,
// river_migration, ...) against db. Call this alongside db.Migrate, not
// instead of it: the two migrators own disjoint sets of tables in the
// same database and neither knows about the other. River's migrations are
// embedded in the river module itself, not checked-in SQL — there's
// nothing here for make check-migration-isolation to see, since that rule
// only governs kurra's own hand-written files under
// internal/db/migrations/.
func Migrate(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("jobqueue: acquire connection for migration lock: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return fmt.Errorf("jobqueue: acquire migration advisory lock: %w", err)
	}
	defer func() {
		// Best-effort: releasing this session's advisory lock, not
		// applying it — nothing useful to do with an error here, and the
		// lock is released anyway the moment conn.Close() above runs if
		// this somehow fails.
		_, _ = conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", migrationLockKey)
	}()

	driver := riverdatabasesql.New(db)
	migrator, err := rivermigrate.New(driver, nil)
	if err != nil {
		return fmt.Errorf("jobqueue: build migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("jobqueue: apply migrations: %w", err)
	}
	return nil
}

// New builds a River client over db via riverdatabasesql — the same
// *sql.DB bun already holds (see internal/db.Connect), not a separate pgx
// pool: nothing queued here is latency-sensitive enough to need River's
// pgx-only LISTEN/NOTIFY fast path, so there's no reason to add pgx as a
// second driver dependency alongside bun's own pgdriver.
//
// workers may be empty (river.NewWorkers()) for a client that only ever
// enqueues/inspects jobs and never runs any — e.g. wiring up riverui with
// no job kinds registered yet.
func New(db *sql.DB, workers *river.Workers, logger *slog.Logger) (*river.Client[*sql.Tx], error) {
	client, err := river.NewClient(riverdatabasesql.New(db), &river.Config{
		Logger:  logger,
		Workers: workers,
	})
	if err != nil {
		return nil, fmt.Errorf("jobqueue: build client: %w", err)
	}
	return client, nil
}
