package jobqueue_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/riverqueue/river"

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
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// Registered before the client.Stop cleanup below, so t.Cleanup's
	// LIFO order runs Stop first and closes the database second — Stop
	// needs a live connection to flush in-flight job completion, and a
	// plain `defer database.Close()` here would instead run before
	// t.Cleanup callbacks fire at all (defers unwind on return, before
	// Cleanup runs), closing the database out from under Stop.
	t.Cleanup(func() { database.Close() })

	if err := jobqueue.Migrate(ctx, database.DB); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Re-running against an already-migrated database must be a no-op,
	// not an error — same expectation db.Migrate's own tests hold it to.
	if err := jobqueue.Migrate(ctx, database.DB); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}

	worked := make(chan struct{}, 1)
	workers := river.NewWorkers()
	river.AddWorker(workers, &testWorker{worked: worked})

	client, err := jobqueue.New(database.DB, workers, nil, nil)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	// Insert validates the job's kind against the client's registered
	// Workers even without Start — no worker needs to actually run for
	// this to exercise Migrate + New wiring end to end.
	if _, err := client.Insert(ctx, testJobArgs{}, nil); err != nil {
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
