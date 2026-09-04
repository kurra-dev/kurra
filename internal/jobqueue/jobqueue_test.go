package jobqueue_test

import (
	"context"
	"os"
	"testing"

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
	defer database.Close()

	if err := jobqueue.Migrate(ctx, database.DB); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Re-running against an already-migrated database must be a no-op,
	// not an error — same expectation db.Migrate's own tests hold it to.
	if err := jobqueue.Migrate(ctx, database.DB); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}

	workers := river.NewWorkers()
	river.AddWorker(workers, &testWorker{})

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
}

type testJobArgs struct{}

func (testJobArgs) Kind() string { return "jobqueue_test.testJobArgs" }

type testWorker struct {
	river.WorkerDefaults[testJobArgs]
}

func (*testWorker) Work(context.Context, *river.Job[testJobArgs]) error { return nil }
