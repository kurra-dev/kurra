package osvingest

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/riverqueue/river"
	"golang.org/x/sync/errgroup"

	"github.com/kurra-dev/kurra/internal/osv"
)

// bootstrapConcurrency bounds how many zip entries are decoded and
// upserted concurrently — bandwidth/DB-write bound work, not CPU bound;
// unmeasured, a conservative starting default.
const bootstrapConcurrency = 8

// bootstrapTimeout bounds one attempt. River re-runs a job it thinks is
// stuck after its rescue window, which the job queue keeps above this.
// A conservative starting value; not yet tuned against real archive sizes.
const bootstrapTimeout = 4 * time.Hour

// recordTimeout bounds the bookkeeping write after a failed attempt, which
// must work even when the attempt's own context is done.
const recordTimeout = 10 * time.Second

// BootstrapArgs triggers a full-archive ingest for one OSV ecosystem —
// enqueued by Reconcile and the hourly coordinator for an enabled
// ecosystem that has none or needs a new one, never on a schedule
// (DeltaSyncArgs is the recurring path, and refuses to run at all until a
// bootstrap has completed once — see delta.go).
type BootstrapArgs struct {
	// Ecosystem is OSV's own ecosystem directory name (e.g. "npm",
	// "PyPI", "Go"), not kurra's registry.Adapter name — see
	// osv.NormalizeEcosystem.
	Ecosystem string `json:"ecosystem" river:"unique"`
}

func (BootstrapArgs) Kind() string { return "osv.bootstrap_ecosystem" }

// InsertOpts sets MaxAttempts: 5 (rare, expensive, worth retrying harder
// than a routine sync tick) and UniqueOpts so reconciliation running again (a
// restart, several replicas starting together) can never queue two
// concurrent full-archive pulls for the same ecosystem. ByState is explicit:
// River's default unique states include completed (retained for days),
// which would block the next bootstrap; only a job that is queued or
// running counts, so a fresh one after a discarded or cancelled
// predecessor is never blocked by the old row.
func (BootstrapArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 5,
		Queue:       QueueOSVIngest,
		UniqueOpts:  uniqueInFlight,
	}
}

// BootstrapWorker runs BootstrapArgs as a real River job.
type BootstrapWorker struct {
	river.WorkerDefaults[BootstrapArgs]

	Store   osv.Store
	Metrics *Metrics
	Changes ChangeListener // optional
	// httpClient is overridable by tests (see bootstrap_test.go); nil
	// means newHTTPClient() at Work time.
	httpClient *http.Client
}

var _ river.Worker[BootstrapArgs] = (*BootstrapWorker)(nil)

// Timeout lifts River's one-minute default; a full archive ingest is slow.
func (w *BootstrapWorker) Timeout(*river.Job[BootstrapArgs]) time.Duration {
	return bootstrapTimeout
}

func (w *BootstrapWorker) Work(ctx context.Context, job *river.Job[BootstrapArgs]) error {
	eco := job.Args.Ecosystem
	state, ok, err := w.Store.GetSyncState(ctx, eco)
	if err != nil {
		return fmt.Errorf("osvingest: bootstrap: load sync state for %s: %w", eco, err)
	}
	if !ok || !state.Enabled {
		// Disabled after this job was enqueued.
		return nil
	}

	started := time.Now()
	newest, err := w.ingest(ctx, eco)
	if err != nil {
		return w.failed(ctx, eco, state, err)
	}

	now := time.Now()
	var never time.Time
	noFailures := 0
	if err := w.Store.RecordSync(ctx, eco, osv.SyncProgress{
		LastFullSyncAt:       &now,
		ModifiedCursor:       &newest,
		LastCheckedAt:        &now,
		BootstrapAttemptedAt: &never,
		BootstrapFailures:    &noFailures,
	}); err != nil {
		return fmt.Errorf("osvingest: bootstrap: record sync for %s: %w", eco, err)
	}
	w.Metrics.bootstrapped(ctx, eco, now.Sub(started))
	remaining, err := pendingBootstraps(ctx, w.Store)
	if err != nil {
		slog.InfoContext(ctx, "osvingest: bootstrap complete", "ecosystem", eco, "duration", now.Sub(started))
		return nil
	}
	slog.InfoContext(ctx, "osvingest: bootstrap complete", "ecosystem", eco, "duration", now.Sub(started), "remaining", remaining)
	if remaining == 0 {
		slog.InfoContext(ctx, "osvingest: every enabled ecosystem has its OSV advisory data; the first import is finished")
	}
	return nil
}

// pendingBootstraps counts the enabled ecosystems still waiting for a full
// import.
func pendingBootstraps(ctx context.Context, store osv.Store) (int, error) {
	enabled, err := store.ListEnabledEcosystems(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, eco := range enabled {
		state, ok, err := store.GetSyncState(ctx, eco)
		if err != nil {
			return 0, err
		}
		if ok && needsBootstrap(state) {
			n++
		}
	}
	return n, nil
}

// ingest downloads and imports the ecosystem's archive, returning the newest
// record's modified time.
func (w *BootstrapWorker) ingest(ctx context.Context, eco string) (time.Time, error) {
	client := w.httpClient
	if client == nil {
		client = newHTTPClient()
	}

	url := ecosystemURL(eco, "all.zip")

	tmp, err := os.CreateTemp("", "osv-bootstrap-*.zip")
	if err != nil {
		return time.Time{}, fmt.Errorf("osvingest: bootstrap: create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()

	// archive/zip needs an io.ReaderAt to read the central directory at
	// the tail of the file — a true single-pass stream straight from the
	// HTTP response body isn't possible with the stdlib zip reader.
	// Spooling to a temp file on disk (never fully in memory) is what
	// actually satisfies "don't load the whole archive into memory": disk
	// holds the (potentially 100s of MB compressed, for a busy ecosystem)
	// bytes, and every entry inside is still decoded one at a time below.
	size, err := download(ctx, client, url, tmp)
	if err != nil {
		return time.Time{}, fmt.Errorf("osvingest: bootstrap: download %s: %w", url, err)
	}

	zr, err := zip.NewReader(tmp, size)
	if err != nil {
		return time.Time{}, fmt.Errorf("osvingest: bootstrap: open zip: %w", err)
	}
	return ingestZipEntries(ctx, zr, w.Store, w.Changes, eco)
}

// failed records a failed attempt so the coordinator backs off, and turns a
// permanent client error into a job cancel instead of burning attempts. A
// context cancelled by shutdown is not the ecosystem's fault and counts for
// nothing.
func (w *BootstrapWorker) failed(ctx context.Context, eco string, state osv.SyncState, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	slog.WarnContext(ctx, "osvingest: bootstrap attempt failed", "ecosystem", eco, "failures", state.BootstrapFailures+1, "err", err)
	w.Metrics.failure(ctx, eco, "bootstrap")

	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	now := time.Now()
	failures := state.BootstrapFailures + 1
	if recErr := w.Store.RecordSync(recCtx, eco, osv.SyncProgress{BootstrapAttemptedAt: &now, BootstrapFailures: &failures}); recErr != nil {
		slog.WarnContext(ctx, "osvingest: bootstrap: record failed attempt", "ecosystem", eco, "err", recErr)
	}

	if isPermanentStatus(err) {
		return river.JobCancel(err)
	}
	return err
}

// kurraEcosystemFor resolves osvEcosystem's own kurra adapter name (the
// unqualified form — osv.NormalizeEcosystem's release qualifier, if any,
// doesn't apply at the ecosystem-sync-state grain, which tracks one row
// per OSV *directory*, e.g. "Alpine:v3.17" as a whole).
func kurraEcosystemFor(osvEcosystem string) string {
	_, _, kurra := osv.NormalizeEcosystem(osvEcosystem)
	return kurra
}

// download streams the response body into dst, returning the number of
// bytes written — see BootstrapWorker.ingest's doc for why this spools to
// disk rather than reading the zip directly from the response body. The
// download has no overall time limit, only the job's own timeout and an idle
// watchdog.
func download(ctx context.Context, client *http.Client, url string, dst *os.File) (int64, error) {
	return downloadIdle(ctx, client, url, dst, idleReadTimeout)
}

func downloadIdle(ctx context.Context, client *http.Client, url string, dst *os.File, idle time.Duration) (int64, error) {
	body, err := openStream(ctx, client, url, idle)
	if err != nil {
		return 0, err
	}
	defer func() { _ = body.Close() }()
	return io.Copy(dst, body)
}

// ingestZipEntries decodes and upserts every *.json entry in zr with
// bounded concurrency (bootstrapConcurrency), each worker writing its
// records in batches, returning the newest osv.Vulnerability.Modified
// timestamp seen across all of them — the value BootstrapWorker.Work
// records as the delta-sync cursor. Plain, river-agnostic logic (no
// *river.Job) so it's unit-testable against an in-memory zip fixture and a
// fake osv.Store — same "plain logic vs. thin River adapter" split
// advisory.Sweep/SweepWorker already establishes.
func ingestZipEntries(ctx context.Context, zr *zip.Reader, store osv.Store, changes ChangeListener, ecosystemLabel string) (time.Time, error) {
	g, gctx := errgroup.WithContext(ctx)

	files := make(chan *zip.File)
	g.Go(func() error {
		defer close(files)
		for _, f := range zr.File {
			if !strings.HasSuffix(f.Name, ".json") {
				continue
			}
			select {
			case files <- f:
			case <-gctx.Done():
				return gctx.Err()
			}
		}
		return nil
	})

	var mu sync.Mutex
	var newest time.Time

	for range bootstrapConcurrency {
		g.Go(func() error {
			b := &batcher{store: store, changes: changes}
			var localNewest time.Time
			for f := range files {
				v, err := decodeZipEntry(f)
				if err != nil {
					return fmt.Errorf("osvingest: bootstrap: decode %s: %w", f.Name, err)
				}
				if err := b.add(gctx, v); err != nil {
					return fmt.Errorf("osvingest: bootstrap: upsert batch: %w", err)
				}
				if v.Modified.After(localNewest) {
					localNewest = v.Modified
				}
			}
			if err := b.flush(gctx); err != nil {
				return fmt.Errorf("osvingest: bootstrap: upsert batch: %w", err)
			}

			mu.Lock()
			if localNewest.After(newest) {
				newest = localNewest
			}
			mu.Unlock()
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return time.Time{}, err
	}
	if newest.IsZero() {
		slog.WarnContext(ctx, "osvingest: bootstrap: archive had no .json entries", "ecosystem", ecosystemLabel)
	}
	return newest, nil
}

func decodeZipEntry(f *zip.File) (osv.Vulnerability, error) {
	rc, err := f.Open()
	if err != nil {
		return osv.Vulnerability{}, err
	}
	defer func() { _ = rc.Close() }()

	var raw json.RawMessage
	if err := json.NewDecoder(rc).Decode(&raw); err != nil {
		return osv.Vulnerability{}, err
	}
	return osv.ParseVulnerability(raw)
}
