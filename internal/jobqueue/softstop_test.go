package jobqueue

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/db"
)

func TestRiverConfig(t *testing.T) {
	extra := map[string]river.QueueConfig{"bulk": {MaxWorkers: 2}}
	cases := []struct {
		name         string
		opts         Options
		wantSoftStop time.Duration
		wantRetain   time.Duration
	}{
		{"zero options keep River's defaults", Options{}, 0, 0},
		{"soft stop is passed through", Options{SoftStopTimeout: 20 * time.Second}, 20 * time.Second, 0},
		{"retention is passed through", Options{CompletedJobRetention: time.Hour}, 0, time.Hour},
		{"both", Options{SoftStopTimeout: 5 * time.Second, CompletedJobRetention: time.Hour}, 5 * time.Second, time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := riverConfig(river.NewWorkers(), extra, tracenoop.NewTracerProvider(), nil, nil, tc.opts)
			if cfg.SoftStopTimeout != tc.wantSoftStop {
				t.Errorf("SoftStopTimeout = %v, want %v", cfg.SoftStopTimeout, tc.wantSoftStop)
			}
			if cfg.CompletedJobRetentionPeriod != tc.wantRetain {
				t.Errorf("CompletedJobRetentionPeriod = %v, want %v", cfg.CompletedJobRetentionPeriod, tc.wantRetain)
			}
			if q := cfg.Queues[river.QueueDefault]; q.MaxWorkers != defaultQueueMaxWorkers {
				t.Errorf("default queue = %+v, want %d workers", q, defaultQueueMaxWorkers)
			}
			if q := cfg.Queues["bulk"]; q.MaxWorkers != 2 {
				t.Errorf("extra queue = %+v, want it merged in", q)
			}
			if len(cfg.Middleware) != 2 {
				t.Errorf("middleware = %d, want tracing and tenant", len(cfg.Middleware))
			}
		})
	}
}

const softStopQueue = "jobqueue_softstop_test"

type softStopArgs struct{}

func (softStopArgs) Kind() string { return "jobqueue_test.softstop_block" }
func (softStopArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: softStopQueue, MaxAttempts: 1}
}

// blockingWorker runs until its job context ends or release is closed, and
// reports which.
type blockingWorker struct {
	river.WorkerDefaults[softStopArgs]
	started chan struct{}
	release chan struct{}
	ended   chan bool // true when the job context was cancelled
}

func (w *blockingWorker) Work(ctx context.Context, _ *river.Job[softStopArgs]) error {
	w.started <- struct{}{}
	select {
	case <-ctx.Done():
		w.ended <- true
		return ctx.Err()
	case <-w.release:
		w.ended <- false
		return nil
	}
}

type softStopRig struct {
	pool        *pgxpool.Pool
	client      *river.Client[pgx.Tx]
	worker      *blockingWorker
	cancelStart context.CancelFunc
}

// newSoftStopRig starts a client built with opts over a real database, with
// one running job that blocks. It self-skips without KURRA_TEST_DATABASE_URL.
func newSoftStopRig(t *testing.T, opts Options) *softStopRig {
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
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM river_job WHERE queue = $1`, softStopQueue)
	}
	clean()
	t.Cleanup(clean)

	w := &blockingWorker{started: make(chan struct{}, 1), release: make(chan struct{}), ended: make(chan bool, 1)}
	workers := river.NewWorkers()
	river.AddWorker(workers, w)
	client, err := newClient(pool, workers, map[string]river.QueueConfig{softStopQueue: {MaxWorkers: 1}},
		tracenoop.NewTracerProvider(), nil, nil, opts)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	if _, err := client.Insert(ctx, softStopArgs{}, nil); err != nil {
		t.Fatalf("insert: %v", err)
	}

	startCtx, cancelStart := context.WithCancel(context.Background())
	if err := client.Start(startCtx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		cancelStart()
		select {
		case <-w.release:
		default:
			close(w.release)
		}
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Stop(stopCtx)
	})
	select {
	case <-w.started:
	case <-time.After(15 * time.Second):
		t.Fatal("the job never started")
	}
	return &softStopRig{pool: pool, client: client, worker: w, cancelStart: cancelStart}
}

func (r *softStopRig) jobState(t *testing.T) string {
	t.Helper()
	var state string
	if err := r.pool.QueryRow(context.Background(), `SELECT state::text FROM river_job WHERE queue = $1`, softStopQueue).Scan(&state); err != nil {
		t.Fatalf("read job state: %v", err)
	}
	return state
}

// Characterization of River with no soft-stop window: ending the Start
// context cancels the contexts of running jobs at once. This is what kurra's
// client did before it set a window, and what a zero SoftStopTimeout still
// means.
func TestStartContextEndCancelsRunningJobsWithoutASoftStop(t *testing.T) {
	r := newSoftStopRig(t, Options{})
	r.cancelStart()
	select {
	case cancelled := <-r.worker.ended:
		if !cancelled {
			t.Fatal("job ended without its context being cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("job context was not cancelled when the Start context ended")
	}
}

// With a soft-stop window, ending the Start context only stops fetching: a
// running job keeps its context and may finish.
func TestSoftStopLetsARunningJobFinish(t *testing.T) {
	r := newSoftStopRig(t, Options{SoftStopTimeout: 30 * time.Second})
	r.cancelStart()

	select {
	case <-r.worker.ended:
		t.Fatal("job was stopped inside the soft-stop window")
	case <-time.After(500 * time.Millisecond):
	}

	close(r.worker.release)
	if cancelled := <-r.worker.ended; cancelled {
		t.Fatal("job context was cancelled although the job finished inside the window")
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.client.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := r.jobState(t); got != "completed" {
		t.Errorf("job state = %q, want completed", got)
	}
}

// A job that outlasts the window has its context cancelled when it ends.
func TestSoftStopCancelsAJobThatOutlastsTheWindow(t *testing.T) {
	const window = time.Second
	r := newSoftStopRig(t, Options{SoftStopTimeout: window})
	start := time.Now()
	r.cancelStart()

	select {
	case cancelled := <-r.worker.ended:
		if !cancelled {
			t.Fatal("job ended without its context being cancelled")
		}
		if took := time.Since(start); took < window-100*time.Millisecond {
			t.Fatalf("job cancelled after %v, before the %v window", took, window)
		}
	case <-time.After(window + 10*time.Second):
		t.Fatal("job context was never cancelled")
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.client.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	// River puts an interrupted job back for a fresh attempt, so the job a
	// shutdown cancels runs again on the next start.
	if got := r.jobState(t); got != "available" {
		t.Errorf("job state = %q, want available", got)
	}
}

// Stop with a context shorter than the window returns that context's error
// and leaves the client stoppable; this is the path run takes when the window
// and the Stop deadline disagree.
func TestSoftStopStopContextShorterThanTheWindow(t *testing.T) {
	r := newSoftStopRig(t, Options{SoftStopTimeout: 30 * time.Second})
	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := r.client.Stop(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop = %v, want context.DeadlineExceeded", err)
	}
	close(r.worker.release)
	long, cancelLong := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelLong()
	if err := r.client.Stop(long); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}
