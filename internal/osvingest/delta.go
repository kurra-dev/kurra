package osvingest

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/riverqueue/river"
	"golang.org/x/sync/errgroup"

	"github.com/kurra-dev/kurra/internal/osv"
)

// deltaConcurrency bounds how many changed-ID fetches run at once during
// one delta sync — same reasoning as bootstrapConcurrency.
const deltaConcurrency = 8

const (
	// deltaChunkThreshold is the pending-record count above which a delta
	// works through its backlog in chunks, committing the cursor after each,
	// so a job that runs out of time keeps what it finished. Smaller backlogs
	// run as one chunk. Not yet tuned against real backlogs.
	deltaChunkThreshold = 20_000
	// deltaChunkSize is how many records a chunk aims for; it ends at the next
	// change of timestamp.
	deltaChunkSize = 5_000
	// staleAfter is how long an ecosystem may go without any successful check
	// before a large backlog is taken as a sign that re-importing the whole
	// archive is cheaper than catching up.
	staleAfter = 30 * 24 * time.Hour
)

// DeltaSyncArgs re-syncs one OSV ecosystem against whatever's changed
// since its last recorded cursor — see DeltaSyncCoordinatorWorker
// (coordinator.go) for how these get enqueued on an hourly tick, one per
// currently-enabled ecosystem.
type DeltaSyncArgs struct {
	// Ecosystem is OSV's own ecosystem directory name, exactly as
	// BootstrapArgs.Ecosystem.
	Ecosystem string `json:"ecosystem" river:"unique"`
}

func (DeltaSyncArgs) Kind() string { return "osv.delta_sync_ecosystem" }

// InsertOpts sets MaxAttempts: 3 — a delta tick failing has no waiting
// caller and no user-visible symptom (the next hourly tick re-syncs
// regardless), same reasoning internal/advisory.SweepArgs gives for its
// own 3. Uniqueness counts only queued or running jobs, so a completed
// one never suppresses the next hourly insert.
func (DeltaSyncArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		Queue:       QueueOSVIngest,
		UniqueOpts:  uniqueInFlight,
	}
}

// DeltaSyncWorker runs DeltaSyncArgs as a real River job.
type DeltaSyncWorker struct {
	river.WorkerDefaults[DeltaSyncArgs]

	Store      osv.Store
	Metrics    *Metrics
	Changes    ChangeListener // optional
	httpClient *http.Client   // overridable by tests, nil means newHTTPClient()

	// Chunking overrides for tests; zero means the defaults above.
	chunkThreshold int
	chunkSize      int
}

var _ river.Worker[DeltaSyncArgs] = (*DeltaSyncWorker)(nil)

// Timeout lifts River's one-minute default; a delta sync can touch many records.
func (w *DeltaSyncWorker) Timeout(*river.Job[DeltaSyncArgs]) time.Duration { return 30 * time.Minute }

func (w *DeltaSyncWorker) Work(ctx context.Context, job *river.Job[DeltaSyncArgs]) error {
	err := w.sync(ctx, job.Args.Ecosystem)
	var cancelErr *river.JobCancelError
	if err != nil && !errors.Is(ctx.Err(), context.Canceled) && !errors.As(err, &cancelErr) {
		w.Metrics.failure(ctx, job.Args.Ecosystem, "delta")
	}
	return err
}

func (w *DeltaSyncWorker) sync(ctx context.Context, eco string) error {
	state, ok, err := w.Store.GetSyncState(ctx, eco)
	if err != nil {
		return fmt.Errorf("osvingest: delta: load sync state for %s: %w", eco, err)
	}
	if !ok || state.LastFullSyncAt.IsZero() {
		// Never bootstrapped — a delta sync with no baseline can't tell
		// "new" from "already have it". This is a terminal condition for
		// this job (enqueueing a bootstrap is Reconcile's and the
		// coordinator's concern), not a transient failure worth retrying.
		return river.JobCancel(fmt.Errorf("osvingest: delta: %s has no prior full sync, run bootstrap first", eco))
	}
	if !state.Enabled {
		// Disabled after this job was enqueued.
		return nil
	}
	if needsBootstrap(state) {
		// A new full import is pending; catching up on top of it is wasted.
		return nil
	}

	client := w.httpClient
	if client == nil {
		client = newHTTPClient()
	}

	url := ecosystemURL(eco, "modified_id.csv")
	body, err := openSmall(ctx, client, url)
	if err != nil {
		return fmt.Errorf("osvingest: delta: fetch modified_id.csv for %s: %w", eco, err)
	}
	rows, err := scanModifiedIDs(ctx, body, state.ModifiedCursor)
	_ = body.Close()
	if err != nil {
		return fmt.Errorf("osvingest: delta: parse modified_id.csv for %s: %w", eco, err)
	}

	now := time.Now()
	if len(rows) == 0 {
		if err := w.Store.RecordSync(ctx, eco, osv.SyncProgress{LastCheckedAt: &now}); err != nil {
			return fmt.Errorf("osvingest: delta: record check for %s: %w", eco, err)
		}
		return nil
	}

	threshold, size := w.chunkThreshold, w.chunkSize
	if threshold <= 0 {
		threshold = deltaChunkThreshold
	}
	if size <= 0 {
		size = deltaChunkSize
	}

	chunked := len(rows) > threshold
	if chunked && now.Sub(maxTime(state.LastCheckedAt, state.LastDeltaSyncAt, state.LastFullSyncAt)) > staleAfter {
		slog.WarnContext(ctx, "osvingest: delta: backlog too large to catch up, flagging a new full import",
			"ecosystem", eco, "pending", len(rows))
		noFailures := 0
		if err := w.Store.RecordSync(ctx, eco, osv.SyncProgress{BootstrapAttemptedAt: &staleMarker, BootstrapFailures: &noFailures}); err != nil {
			return fmt.Errorf("osvingest: delta: flag %s for a new full import: %w", eco, err)
		}
		return nil
	}

	// Oldest first, so a cursor committed after a chunk never skips an older
	// record that has not been processed.
	slices.SortStableFunc(rows, func(a, b modifiedRow) int { return a.Modified.Compare(b.Modified) })
	chunks := [][]modifiedRow{rows}
	if chunked {
		chunks = splitChunks(rows, size)
	}

	for _, chunk := range chunks {
		ids := make([]string, len(chunk))
		for i, r := range chunk {
			ids[i] = r.ID
		}
		if err := fetchAndUpsertIDs(ctx, client, w.Store, w.Changes, eco, ids); err != nil {
			return err
		}
		cursor, done := chunk[len(chunk)-1].Modified, time.Now()
		if err := w.Store.RecordSync(ctx, eco, osv.SyncProgress{ModifiedCursor: &cursor, LastDeltaSyncAt: &done}); err != nil {
			return fmt.Errorf("osvingest: delta: record sync for %s: %w", eco, err)
		}
	}

	checked := time.Now()
	if err := w.Store.RecordSync(ctx, eco, osv.SyncProgress{LastCheckedAt: &checked}); err != nil {
		return fmt.Errorf("osvingest: delta: record check for %s: %w", eco, err)
	}
	return nil
}

// modifiedRow is one line of modified_id.csv.
type modifiedRow struct {
	ID       string
	Modified time.Time
}

// splitChunks cuts rows (sorted oldest first) into chunks of about size,
// ending each only where the timestamp changes: the scan after a committed
// cursor is strictly newer, so a second row with the cursor's own timestamp
// in a later chunk would be lost.
func splitChunks(rows []modifiedRow, size int) [][]modifiedRow {
	var chunks [][]modifiedRow
	start := 0
	for i := 1; i < len(rows); i++ {
		if i-start >= size && !rows[i].Modified.Equal(rows[i-1].Modified) {
			chunks = append(chunks, rows[start:i])
			start = i
		}
	}
	return append(chunks, rows[start:])
}

// scanModifiedIDs reads r (an OSV modified_id.csv body — reverse-
// chronological rows of "<RFC3339 modified timestamp>,<id>") and returns
// every row newer than since, in file order (newest first).
// Stops reading the instant a row's timestamp is at or before since,
// rather than draining the rest of a file that can run into the tens of
// thousands of rows for a busy ecosystem — the whole point of the
// cursor. A row that fails to parse is logged and skipped, not fatal:
// one malformed row must never block every older, still-processable row
// after it.
//
// Plain io.Reader-in logic, no HTTP/River involved, so the early-
// termination behavior is unit-testable against a string fixture — same
// "plain logic vs. thin River adapter" split ingestZipEntries
// (bootstrap.go) and internal/advisory.Sweep/SweepWorker already
// establish.
func scanModifiedIDs(ctx context.Context, r io.Reader, since time.Time) ([]modifiedRow, error) {
	cr := csv.NewReader(bufio.NewReader(r))
	cr.FieldsPerRecord = 2
	cr.ReuseRecord = true

	var rows []modifiedRow
	for {
		rec, readErr := cr.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}

		modified, parseErr := time.Parse(time.RFC3339, rec[0])
		if parseErr != nil {
			slog.WarnContext(ctx, "osvingest: delta: unparseable modified timestamp, skipping row",
				"row", append([]string(nil), rec...), "err", parseErr)
			continue
		}

		if !modified.After(since) {
			// Reverse-chronological file: every row from here on is
			// already covered by the stored cursor.
			break
		}

		rows = append(rows, modifiedRow{ID: rec[1], Modified: modified})
	}

	return rows, nil
}

// fetchAndUpsertIDs fetches <base>/<ecosystem>/<id>.json for each id
// (bounded concurrency) and upserts them in batches. Every upsert is
// idempotent (internal/osv.Store.Upsert's doc), which is what makes
// retrying this whole function after a partial failure safe. A record the
// bucket no longer has (404) is skipped: it was deleted after the list was
// written, and one missing record must not freeze the whole ecosystem.
func fetchAndUpsertIDs(ctx context.Context, client *http.Client, store osv.Store, changes ChangeListener, ecosystem string, ids []string) error {
	g, gctx := errgroup.WithContext(ctx)

	work := make(chan string)
	g.Go(func() error {
		defer close(work)
		for _, id := range ids {
			select {
			case work <- id:
			case <-gctx.Done():
				return gctx.Err()
			}
		}
		return nil
	})

	for range deltaConcurrency {
		g.Go(func() error {
			b := &batcher{store: store, changes: changes}
			for id := range work {
				v, found, err := fetchRecord(gctx, client, ecosystem, id)
				if err != nil {
					return err
				}
				if !found {
					slog.WarnContext(gctx, "osvingest: delta: record listed as changed is gone, skipping", "ecosystem", ecosystem, "id", id)
					continue
				}
				if err := b.add(gctx, v); err != nil {
					return fmt.Errorf("upsert batch: %w", err)
				}
			}
			if err := b.flush(gctx); err != nil {
				return fmt.Errorf("upsert batch: %w", err)
			}
			return nil
		})
	}

	return g.Wait()
}

func fetchRecord(ctx context.Context, client *http.Client, ecosystem, id string) (osv.Vulnerability, bool, error) {
	body, err := openSmall(ctx, client, ecosystemURL(ecosystem, id+".json"))
	if err != nil {
		if isNotFound(err) {
			return osv.Vulnerability{}, false, nil
		}
		return osv.Vulnerability{}, false, fmt.Errorf("fetch %s: %w", id, err)
	}
	defer func() { _ = body.Close() }()

	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		return osv.Vulnerability{}, false, fmt.Errorf("decode %s: %w", id, err)
	}
	v, err := osv.ParseVulnerability(raw)
	if err != nil {
		return osv.Vulnerability{}, false, fmt.Errorf("parse %s: %w", id, err)
	}
	return v, true, nil
}
