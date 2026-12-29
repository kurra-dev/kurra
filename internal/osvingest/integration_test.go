package osvingest

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
)

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	return dsn
}

// gateWorker holds each job until released, so a test can observe a job
// that is in flight and then completed.
type gateWorker[T river.JobArgs] struct {
	river.WorkerDefaults[T]
	started chan struct{}
	release chan struct{}
}

func (w *gateWorker[T]) Work(ctx context.Context, _ *river.Job[T]) error {
	w.started <- struct{}{}
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Against real River: a job waiting or running makes the next insert a
// no-op, a completed one does not. Without an explicit state list River's
// default also counts completed jobs, which stay for days, and every
// insert after the first would be dropped.
func TestJobUniqueness_CompletedDoesNotBlockInFlightDoes(t *testing.T) {
	dsn := testDSN(t)
	ctx := context.Background()
	pool, err := db.ConnectPGX(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := jobqueue.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind IN ($1, $2)`, DeltaSyncArgs{}.Kind(), BootstrapArgs{}.Kind())
	}
	clean()
	t.Cleanup(clean)

	deltaGate := &gateWorker[DeltaSyncArgs]{started: make(chan struct{}, 1), release: make(chan struct{})}
	bootGate := &gateWorker[BootstrapArgs]{started: make(chan struct{}, 1), release: make(chan struct{})}
	reg := jobqueue.NewRegistry()
	reg.AddQueues(Queues(DefaultWorkers))
	jobqueue.Register(reg, deltaGate)
	jobqueue.Register(reg, bootGate)
	client, err := reg.Build(ctx, pool, tracenoop.NewTracerProvider(), nil, jobqueue.Options{})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Stop(stopCtx)
	})

	eco := fmt.Sprintf("uniq-%d", time.Now().UnixNano())
	for name, tc := range map[string]struct {
		args    river.JobArgs
		started chan struct{}
		release chan struct{}
	}{
		"delta":     {DeltaSyncArgs{Ecosystem: eco}, deltaGate.started, deltaGate.release},
		"bootstrap": {BootstrapArgs{Ecosystem: eco}, bootGate.started, bootGate.release},
	} {
		first, err := client.Insert(ctx, tc.args, nil)
		if err != nil || first.UniqueSkippedAsDuplicate {
			t.Fatalf("%s: first insert = %+v, %v", name, first, err)
		}
		select {
		case <-tc.started:
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: job never started", name)
		}
		running, err := client.Insert(ctx, tc.args, nil)
		if err != nil {
			t.Fatalf("%s: insert while running: %v", name, err)
		}
		if !running.UniqueSkippedAsDuplicate || running.Job.ID != first.Job.ID {
			t.Errorf("%s: insert while running = job %d skipped=%v, want job %d skipped", name, running.Job.ID, running.UniqueSkippedAsDuplicate, first.Job.ID)
		}

		close(tc.release)
		waitForState(t, pool, first.Job.ID, "completed")

		next, err := client.Insert(ctx, tc.args, nil)
		if err != nil {
			t.Fatalf("%s: insert after completion: %v", name, err)
		}
		if next.UniqueSkippedAsDuplicate || next.Job.ID == first.Job.ID {
			t.Errorf("%s: insert after completion was dropped as a duplicate of the completed job", name)
		}
		// The follow-up job is left to the gate workers' released channel.
		waitForState(t, pool, next.Job.ID, "completed")
	}
}

func waitForState(t *testing.T, pool *pgxpool.Pool, id int64, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var state string
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(context.Background(), `SELECT state::text FROM river_job WHERE id = $1`, id).Scan(&state); err == nil && state == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("job %d is %q, want %q", id, state, want)
}

// Batched upserts from every worker at once complete on a pool far smaller
// than the number of callers, including two ecosystems whose archives share
// records: each call holds one connection and never waits on another.
func TestIngest_BatchedUpsertsCompleteOnASmallPool(t *testing.T) {
	dsn := testDSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	database, err := db.ConnectBounded(ctx, dsn, 2)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	store := osvpg.New(database)
	prefix := fmt.Sprintf("OSVPOOL-%d-", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = database.ExecContext(context.Background(), `DELETE FROM osv_affected_packages WHERE vulnerability_id LIKE ?`, prefix+"%")
		_, _ = database.ExecContext(context.Background(), `DELETE FROM osv_vulnerabilities WHERE id LIKE ?`, prefix+"%")
	})

	// Two archives of 1,500 records each, 1,000 of them in both.
	archive := func(from int) map[string]string {
		entries := map[string]string{}
		for i := from; i < from+1500; i++ {
			id := fmt.Sprintf("%s%05d", prefix, i)
			entries[id+".json"] = fmt.Sprintf(`{"id":%q,"modified":"2024-01-01T00:00:00Z","aliases":["CVE-2024-%05d"],`+
				`"affected":[{"package":{"ecosystem":"npm","name":"pool-%d"},"versions":["1.0.0","2.0.0"]}]}`, id, i, i)
		}
		return entries
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, from := range []int{0, 500} {
		zr := buildZip(t, archive(from))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ingestZipEntries(ctx, zr, store, nil, "npm")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("ingest on a 2-connection pool: %v", err)
		}
	}

	var n int
	if err := database.NewRaw(`SELECT count(*) FROM osv_vulnerabilities WHERE id LIKE ?`, prefix+"%").Scan(ctx, &n); err != nil {
		t.Fatal(err)
	}
	if n != 2000 {
		t.Errorf("stored %d records, want 2000", n)
	}
}
