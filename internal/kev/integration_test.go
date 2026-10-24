package kev

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// gateWorker holds each job until released, so a test can observe a job that
// is in flight and then completed.
type gateWorker struct {
	river.WorkerDefaults[SyncArgs]
	started chan struct{}
	release chan struct{}
}

func (w *gateWorker) Work(ctx context.Context, _ *river.Job[SyncArgs]) error {
	w.started <- struct{}{}
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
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
		_, _ = pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind = $1`, SyncArgs{}.Kind())
	}
	clean()
	t.Cleanup(clean)
	return pool
}

// Against real River and Postgres: a job waiting or running makes the next
// insert a no-op, a completed one does not. The Jobs admin "run now" inserts
// with nil options, so with River's default unique states it would be dropped
// for as long as a finished job is kept.
func TestSyncArgs_CompletedJobDoesNotBlockARunNow(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	gate := &gateWorker{started: make(chan struct{}, 1), release: make(chan struct{})}
	reg := jobqueue.NewRegistry()
	jobqueue.Register(reg, gate)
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

	first, err := client.Insert(ctx, SyncArgs{}, nil)
	if err != nil || first.UniqueSkippedAsDuplicate {
		t.Fatalf("first insert = %+v, %v", first, err)
	}
	select {
	case <-gate.started:
	case <-time.After(15 * time.Second):
		t.Fatal("job never started")
	}
	running, err := client.Insert(ctx, SyncArgs{}, nil)
	if err != nil {
		t.Fatalf("insert while running: %v", err)
	}
	if !running.UniqueSkippedAsDuplicate || running.Job.ID != first.Job.ID {
		t.Errorf("insert while running = job %d skipped=%v, want job %d skipped", running.Job.ID, running.UniqueSkippedAsDuplicate, first.Job.ID)
	}

	close(gate.release)
	waitForState(t, pool, first.Job.ID, "completed")

	next, err := client.Insert(ctx, SyncArgs{}, nil)
	if err != nil {
		t.Fatalf("insert after completion: %v", err)
	}
	if next.UniqueSkippedAsDuplicate || next.Job.ID == first.Job.ID {
		t.Error("a run-now insert after completion was dropped as a duplicate of the completed job")
	}
	waitForState(t, pool, next.Job.ID, "completed")
}

// The registry refuses a worker whose timeout is at or above the rescue window,
// so the real worker must register under the service's own window.
func TestSyncWorker_RegistersUnderTheRescueWindow(t *testing.T) {
	pool := testPool(t)
	reg := jobqueue.NewRegistry()
	jobqueue.Register(reg, &SyncWorker{Store: &fakeStore{}, Client: &Client{}})
	for _, window := range []time.Duration{time.Hour, 8 * time.Hour} {
		if _, err := reg.Build(context.Background(), pool, tracenoop.NewTracerProvider(), nil, jobqueue.Options{RescueStuckJobsAfter: window}); err != nil {
			t.Errorf("Build with a %s rescue window: %v", window, err)
		}
	}
	if _, err := reg.Build(context.Background(), pool, tracenoop.NewTracerProvider(), nil, jobqueue.Options{RescueStuckJobsAfter: 5 * time.Minute}); err == nil {
		t.Error("Build accepted a rescue window no longer than the worker timeout; the check this test relies on is not active")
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
