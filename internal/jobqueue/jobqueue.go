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
	"fmt"
	"log/slog"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"

	"go.opentelemetry.io/otel/trace"
)

// Enqueuer is the narrow seam a job-enqueueing caller needs — satisfied
// structurally by *river.Client[pgx.Tx] (see New) with no import of this
// package's own concrete type required. Exists so a caller like
// cache.Gateway's optional job-trigger seam (see enterprise/sbom, kurra's
// first consumer) can depend on "something that can insert a River job"
// without depending on jobqueue or river's Client type directly — same
// reasoning as cache.BlocklistChecker's structural-interface pattern.
type Enqueuer interface {
	Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
}

// migrationLockKey is the pg_advisory_lock key rivermigrate's own
// migration run is wrapped in, so concurrent kurra instances starting up
// at once serialize their River schema migration instead of racing —
// River's docs recommend exactly this. A fixed, arbitrary int64, kurra's
// own reserved key: unrelated to (and can't collide with) bun's own
// migration lock, which is a row in bun_migration_locks, not a Postgres
// advisory lock at all — see internal/db.Migrate.
const migrationLockKey = 0x6b757272615f6a71 // "kurra_jq" in ASCII, as a lock key rather than a meaningful value

// Migrate applies River's own schema (river_job, river_leader,
// river_migration, ...) against pool. Call this alongside db.Migrate, not
// instead of it: the two migrators own disjoint sets of tables in the
// same database and neither knows about the other. River's migrations are
// embedded in the river module itself, not checked-in SQL under
// internal/db/migrations/.
//
// pool is a dedicated pgx pool (internal/db.ConnectPGX), not the *sql.DB
// bun's Connect returns — see ConnectPGX's doc for why River needs pgx
// rather than bun's own pgdriver.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("jobqueue: acquire connection for migration lock: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return fmt.Errorf("jobqueue: acquire migration advisory lock: %w", err)
	}
	defer func() {
		// Best-effort: releasing this session's advisory lock, not
		// applying it — nothing useful to do with an error here, and the
		// lock is released anyway the moment conn.Release() above runs if
		// this somehow fails.
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", migrationLockKey)
	}()

	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	if err != nil {
		return fmt.Errorf("jobqueue: build migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("jobqueue: apply migrations: %w", err)
	}
	return nil
}

// New builds a River client over pool via riverpgxv5 — a dedicated pgx
// pool (internal/db.ConnectPGX), not the *sql.DB bun's Connect returns.
// River originally shared bun's pool through riverdatabasesql
// (database/sql), on the reasoning that nothing queued here is
// latency-sensitive enough to need pgx's LISTEN/NOTIFY fast path. That
// reasoning still holds, but it turned out not to matter: bun's pgdriver
// formats query args client-side and mishandles a stray `'` inside a `--`
// comment in one of River's own leader-election queries, corrupting it
// into an unusable statement — see internal/db.ConnectPGX's doc for the
// full mechanism. riverpgxv5 uses Postgres's real extended query
// protocol instead, which doesn't have that failure mode, so the switch
// is for correctness, not performance.
//
// workers may be empty (river.NewWorkers()) for a client that only ever
// enqueues/inspects jobs and never runs any — e.g. wiring up riverui with
// no job kinds registered yet.
//
// extraQueues registers additional named queues beyond river.QueueDefault
// (which is always configured, as before — a caller can't override or
// remove it, only add to it). nil/empty is exactly this function's
// original behavior. A caller whose job kind shouldn't share
// QueueDefault's worker pool — e.g. enterprise/osvingest's bulk archive
// ingestion, which could otherwise starve latency-sensitive jobs like
// enterprise/sbom's sbom.generate — passes its own river.QueueConfig
// here rather than letting Insert implicitly land on "default". Merged
// into, not replacing, the default queue entry.
//
// errorHandler is optional (nil is fine — River's own default retry
// behavior applies with nothing else invoked on error/panic). A job kind
// that needs to distinguish a terminal failure from an in-progress retry
// (e.g. enterprise/sbom's ErrorHandler, which only writes a document's
// status to "failed" once River itself has given up — see
// the SBOM design's "Failed generation" section) supplies one here.
//
// Queues always names River's own "default" queue (river.QueueDefault),
// with room for defaultQueueMaxWorkers concurrent jobs — every job kind
// without its own Queue in InsertOpts runs on it. A process that runs
// jobs builds exactly one client through Registry.Build; New is for
// query-only clients and tests. Configured unconditionally, including for a
// query-only client with no Workers (e.g. riverui's): harmless there —
// nothing to dequeue without a matching Worker registered — but load-
// bearing the moment a real Worker is: river.Client.Start refuses to
// start if a client has Workers registered but no matching Queues, which
// enterprise/sbom's Start call (enterprise/wiring/sbom.go) actually
// exercises, unlike this package's own client-with-Workers test, which
// only Inserts.
//
// tp is never nil in practice — every caller passes internal/
// observability.Providers.TracerProvider, a genuine no-op when tracing is
// disabled — and wires every job insert/execution through
// tracingMiddleware (see tracing.go) so the trace an inserting caller was
// part of (an HTTP request, another job's own execution span, ...) is
// always resumed as a real parent span, wherever/whenever the job
// actually runs, without every job kind's own Trigger/Worker needing to
// know anything about OpenTelemetry itself.
func New(pool *pgxpool.Pool, workers *river.Workers, extraQueues map[string]river.QueueConfig, tp trace.TracerProvider, logger *slog.Logger, errorHandler river.ErrorHandler) (*river.Client[pgx.Tx], error) {
	return newClient(pool, workers, extraQueues, tp, logger, errorHandler, Options{})
}

func newClient(pool *pgxpool.Pool, workers *river.Workers, extraQueues map[string]river.QueueConfig, tp trace.TracerProvider, logger *slog.Logger, errorHandler river.ErrorHandler, opts Options) (*river.Client[pgx.Tx], error) {
	client, err := river.NewClient(riverpgxv5.New(pool), riverConfig(workers, extraQueues, tp, logger, errorHandler, opts))
	if err != nil {
		return nil, fmt.Errorf("jobqueue: build client: %w", err)
	}
	return client, nil
}

// riverConfig is the River configuration newClient builds a client from.
// River's client exposes no accessor for its configuration, so it is built
// here, where a test can read it.
func riverConfig(workers *river.Workers, extraQueues map[string]river.QueueConfig, tp trace.TracerProvider, logger *slog.Logger, errorHandler river.ErrorHandler, opts Options) *river.Config {
	queues := map[string]river.QueueConfig{
		river.QueueDefault: {MaxWorkers: defaultQueueMaxWorkers},
	}
	maps.Copy(queues, extraQueues)

	return &river.Config{
		Logger:                      logger,
		Workers:                     workers,
		ErrorHandler:                errorHandler,
		Queues:                      queues,
		CompletedJobRetentionPeriod: opts.CompletedJobRetention,
		RescueStuckJobsAfter:        opts.RescueStuckJobsAfter,
		SoftStopTimeout:             opts.SoftStopTimeout,
		Middleware: []rivertype.Middleware{
			&tracingMiddleware{tracer: tp.Tracer("kurra/jobqueue")},
			&tenantMiddleware{},
		},
	}
}

// defaultQueueMaxWorkers bounds how many jobs this process runs
// concurrently off the default queue. No load data to size this against
// yet (enterprise/sbom is the only real consumer) — picked as a
// reasonable single-instance default, not a measured one; revisit once
// there's a second job kind or real production volume to size against.
const defaultQueueMaxWorkers = 10
