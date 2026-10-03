package jobqueue_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/riverqueue/river"

	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// TestMigrateAndClient exercises Migrate against a real PostgreSQL
// database (River's own schema, disjoint from kurra's own migrated
// tables — see Migrate's doc), then builds a client over the same
// connection and confirms it can actually round-trip a job. Skipped
// unless KURRA_TEST_DATABASE_URL is set, matching internal/db's own
// TestPlatformIntegration.
func TestMigrateAndClient(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()

	// jobqueue.Migrate/New take a dedicated pgx pool, not bun's *sql.DB —
	// see internal/db.ConnectPGX's doc for why River needs pgx rather
	// than bun's own pgdriver.
	pool, err := db.ConnectPGX(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pgx: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := jobqueue.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Re-running against an already-migrated database must be a no-op,
	// not an error — same expectation db.Migrate's own tests hold it to.
	if err := jobqueue.Migrate(ctx, pool); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}

	worked := make(chan struct{}, 1)
	workers := river.NewWorkers()
	river.AddWorker(workers, &testWorker{worked: worked})

	// A queue only this test's client works, so another process sharing
	// the database (e.g. a running dev server) can't take the job.
	const testQueue = "jobqueue_test_isolated"
	client, err := jobqueue.New(pool, workers, map[string]river.QueueConfig{
		testQueue: {MaxWorkers: 1},
	}, tracenoop.NewTracerProvider(), nil, nil)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	// Insert validates the job's kind against the client's registered
	// Workers even without Start — no worker needs to actually run for
	// this to exercise Migrate + New wiring end to end.
	if _, err := client.Insert(ctx, testJobArgs{}, &river.InsertOpts{Queue: testQueue}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Start is what actually needs New's client to have Queues
	// configured, not just Workers — a client with Workers but no
	// matching Queues refuses to start at all (this is the failure mode
	// enterprise/sbom's real Start call hit before jobqueue.New set a
	// default queue: Insert alone, above, never exercised it). Stopped
	// via t.Cleanup, same pattern cmd/kurra's own callers use.
	if err := client.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Stop(stopCtx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})

	select {
	case <-worked:
	case <-time.After(5 * time.Second):
		t.Fatal("job was inserted but never worked — Start() didn't actually pick it up")
	}

	// Regression check for the leader-election bug this test wouldn't
	// otherwise catch: dequeuing a job (above) doesn't need leadership,
	// only River's periodic maintenance services (scheduler, rescuer,
	// queue cleanup) do — see internal/db.ConnectPGX's doc. A client
	// alone against the database should win the lease within a couple of
	// election intervals; if it never does, river_leader stays empty
	// forever and the elector's background goroutine just logs and
	// retries silently, which is exactly what shipped unnoticed before.
	var leaderID string
	hasLeader := func() bool {
		return pool.QueryRow(ctx, "SELECT leader_id FROM river_leader").Scan(&leaderID) == nil
	}
	deadline := time.Now().Add(10 * time.Second)
	for !hasLeader() && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	// Another process sharing the database (e.g. a running dev server)
	// may legitimately hold the lease, so any elected leader passes.
	if leaderID == "" {
		t.Fatalf("no client won leadership (river_leader is empty) — see the elector's own error log for why")
	}
}

type testJobArgs struct{}

func (testJobArgs) Kind() string { return "jobqueue_test.testJobArgs" }

type testWorker struct {
	river.WorkerDefaults[testJobArgs]
	worked chan<- struct{}
}

func (w *testWorker) Work(context.Context, *river.Job[testJobArgs]) error {
	w.worked <- struct{}{}
	return nil
}
