package homebrewpackage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/osv"
)

const (
	// AdvisoriesFile is Homebrew's advisory feed: every formula's OSV
	// records, published by Homebrew rather than osv.dev.
	AdvisoriesFile = "advisories.json"
	// OSVFamily is the OSV ecosystem Homebrew's records name.
	OSVFamily = "Homebrew"
	// homebrewIDPrefix starts the id of every record Homebrew issues.
	homebrewIDPrefix = "BREW-"
	// AdvisoriesInterval is how often the feed is read; whether a read is due
	// is looked at every CheckInterval.
	AdvisoriesInterval = time.Hour

	// maxAdvisoryBytes caps the feed once decompressed; it is about 75 MB.
	maxAdvisoryBytes = 1 << 30
	// advisoryBatch is how many changed records one write carries.
	advisoryBatch = 500
	// minWithdrawals is the fewest records one run may withdraw; a tenth of
	// those held is allowed when that is more. A feed that drops more is
	// refused, and nothing it dropped is withdrawn.
	minWithdrawals = 50
	// minSkips is the fewest unreadable records a feed may have; a
	// hundredth of its records is allowed when that is more.
	minSkips = 10

	advisoryWorkerTimeout = 20 * time.Minute
)

// ErrMalformedAdvisories is returned for an advisory feed that is not
// complete or not the expected shape. Records read before the fault are
// kept; none is withdrawn.
var ErrMalformedAdvisories = errors.New("homebrew advisory feed malformed")

// AdvisoryArgs is the job that ingests Homebrew's advisory feed. It has no
// arguments.
type AdvisoryArgs struct{}

func (AdvisoryArgs) Kind() string { return "homebrew.advisories" }

// InsertOpts are the seed job's.
func (AdvisoryArgs) InsertOpts() river.InsertOpts { return SeedArgs{}.InsertOpts() }

// AdvisoryStore is the OSV store, as the feed job writes it.
type AdvisoryStore interface {
	GetSyncState(ctx context.Context, osvEcosystem string) (osv.SyncState, bool, error)
	RecordSync(ctx context.Context, osvEcosystem string, p osv.SyncProgress) error
	UpsertBatch(ctx context.Context, vs []osv.Vulnerability) error
	// ModifiedByID is the modified time of each live record of osvEcosystem.
	ModifiedByID(ctx context.Context, osvEcosystem string) (map[string]time.Time, error)
	// WithdrawAbsent withdraws osvEcosystem's live records not in present,
	// none when that is more than limit (osv.ErrTooManyWithdrawals).
	WithdrawAbsent(ctx context.Context, osvEcosystem string, present []string, at time.Time, limit int) (int, error)
}

// AdvisoryWorker keeps Homebrew's OSV records current from its advisory feed,
// while a homebrew registry exists and OSV sync is enabled.
type AdvisoryWorker struct {
	river.WorkerDefaults[AdvisoryArgs]

	Store   Store
	OSV     AdvisoryStore
	Client  *MetadataClient
	Metrics *Metrics
	Logger  *slog.Logger
	// Now is overridable by tests.
	Now func() time.Time

	mu sync.Mutex
	// refusedAt is when this replica last refused the feed. A refused feed
	// publishes no generation, so without it every check would fetch the
	// whole feed again; it is tried once an AdvisoriesInterval instead.
	refusedAt time.Time
}

var _ river.Worker[AdvisoryArgs] = (*AdvisoryWorker)(nil)

func (w *AdvisoryWorker) Timeout(*river.Job[AdvisoryArgs]) time.Duration {
	return advisoryWorkerTimeout
}

func (w *AdvisoryWorker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *AdvisoryWorker) logger() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

func (w *AdvisoryWorker) Work(ctx context.Context, _ *river.Job[AdvisoryArgs]) error {
	result, err := w.sync(ctx)
	if result == resultFresh {
		return nil
	}
	if err == nil {
		w.Metrics.advisoryRun(ctx, result)
		return nil
	}
	result = resultFailed
	if errors.Is(err, ErrMalformedAdvisories) || errors.Is(err, ErrMetadataTooLarge) || errors.Is(err, osv.ErrTooManyWithdrawals) {
		result = resultRejected
	}
	w.Metrics.advisoryRun(ctx, result)
	w.logger().WarnContext(ctx, "homebrew: advisory feed sync failed", "result", result, "err", err)
	if result == resultRejected {
		w.mu.Lock()
		w.refusedAt = w.now()
		w.mu.Unlock()
		return river.JobCancel(err)
	}
	return err
}

func (w *AdvisoryWorker) sync(ctx context.Context) (string, error) {
	inUse, err := w.Store.InUse(ctx)
	if err != nil {
		return "", err
	}
	if !inUse {
		return resultIdle, nil
	}
	state, ok, err := w.OSV.GetSyncState(ctx, OSVFamily)
	if err != nil {
		return "", err
	}
	if !ok || !state.Enabled {
		return resultIdle, nil
	}
	w.mu.Lock()
	refused := !w.refusedAt.IsZero() && w.now().Sub(w.refusedAt) < AdvisoriesInterval
	w.mu.Unlock()
	if refused {
		return resultFresh, nil
	}
	known, err := w.OSV.ModifiedByID(ctx, OSVFamily)
	if err != nil {
		return "", err
	}
	prev, havePrev, err := w.Store.Generation(ctx, AdvisoriesFile)
	if err != nil {
		return "", err
	}
	if havePrev && len(known) > 0 && w.now().Sub(prev.VerifiedAt) < AdvisoriesInterval {
		return resultFresh, nil
	}
	// With nothing held, a 304 would leave nothing held.
	etag := ""
	if havePrev && len(known) > 0 {
		etag = prev.ETag
	}

	var (
		feed advisoryFeed
		sum  hash.Hash
	)
	f, err := w.Client.FetchStream(ctx, AdvisoriesFile, etag, maxAdvisoryBytes, func(r io.Reader) error {
		sum = sha256.New()
		var err error
		feed, err = readAdvisories(io.TeeReader(r, sum), known, func(batch []osv.Vulnerability) error {
			return w.OSV.UpsertBatch(ctx, batch)
		})
		return err
	})
	if feed.written > 0 {
		w.logger().InfoContext(ctx, "homebrew: advisory records written", "written", feed.written)
	}
	if err != nil {
		return "", err
	}
	now := w.now()
	if f.NotModified {
		prev.VerifiedAt = now
		if err := w.OSV.RecordSync(ctx, OSVFamily, osv.SyncProgress{LastCheckedAt: &now}); err != nil {
			return "", err
		}
		return resultNotModified, w.Store.PublishGeneration(ctx, AdvisoriesFile, prev)
	}
	if feed.skipped > 0 {
		w.logger().WarnContext(ctx, "homebrew: advisory records could not be read and were skipped",
			"skipped", feed.skipped, "records", feed.count)
	}
	withdrawn, err := w.OSV.WithdrawAbsent(ctx, OSVFamily, feed.ids, now, max(minWithdrawals, len(known)/10))
	if err != nil {
		return "", err
	}
	progress := osv.SyncProgress{LastFullSyncAt: &now, LastCheckedAt: &now}
	if !feed.maxModified.IsZero() {
		progress.ModifiedCursor = &feed.maxModified
	}
	if err := w.OSV.RecordSync(ctx, OSVFamily, progress); err != nil {
		return "", err
	}
	next := Generation{ContentDigest: "sha256:" + hex.EncodeToString(sum.Sum(nil)), ETag: f.ETag, LastModified: f.LastModified, VerifiedAt: now}
	if err := w.Store.PublishGeneration(ctx, AdvisoriesFile, next); err != nil {
		return "", err
	}
	if feed.written == 0 && withdrawn == 0 {
		return resultUnchanged, nil
	}
	w.logger().InfoContext(ctx, "homebrew: advisory feed applied", "records", feed.count,
		"written", feed.written, "withdrawn", withdrawn, "skipped", feed.skipped)
	return resultApplied, nil
}

// advisoryFeed is what readAdvisories read.
type advisoryFeed struct {
	// ids are the records read, each once.
	ids []string
	// count is how many records the feed holds, skipped ones included.
	count int
	// written are the records whose modified time differed from the one
	// held, or that were not held.
	written int
	skipped int
	// maxModified is the newest modified time read.
	maxModified time.Time
}

// readAdvisories reads the feed, {"meta":{"count":N,...},"advisories":
// {"<formula>":[<OSV record>,...],...}}, from r, and passes write each batch
// of records that differ from known. A record must have a Homebrew id
// (BREW-...), which no other source issues, so it cannot replace another
// family's record of the same id, and name only the formula it is filed
// under; one that does not, or cannot be read, is skipped. A skipped record
// whose Homebrew id can be read still counts as present, so the copy held of
// it is kept rather than withdrawn. The feed is ErrMalformedAdvisories when it
// is not that shape, its count is not the records it holds, or too many are
// skipped.
func readAdvisories(r io.Reader, known map[string]time.Time, write func([]osv.Vulnerability) error) (advisoryFeed, error) {
	var (
		feed  advisoryFeed
		batch []osv.Vulnerability
		meta  *struct {
			Count *int `json:"count"`
		}
	)
	seen := map[string]bool{}
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := write(batch); err != nil {
			return err
		}
		feed.written += len(batch)
		batch = nil
		return nil
	}
	record := func(formula string, raw json.RawMessage) error {
		feed.count++
		v, err := osv.ParseVulnerability(raw)
		homebrewID := err == nil && strings.HasPrefix(v.ID, homebrewIDPrefix)
		if !homebrewID || seen[v.ID] || !namesOnly(v, formula) {
			feed.skipped++
			if homebrewID && !seen[v.ID] {
				seen[v.ID] = true
				feed.ids = append(feed.ids, v.ID)
			}
			return nil
		}
		seen[v.ID] = true
		feed.ids = append(feed.ids, v.ID)
		if v.Modified.After(feed.maxModified) {
			feed.maxModified = v.Modified
		}
		if held, ok := known[v.ID]; ok && held.Equal(v.Modified) {
			return nil
		}
		batch = append(batch, v)
		if len(batch) == advisoryBatch {
			return flush()
		}
		return nil
	}

	dec := json.NewDecoder(r)
	malformed := func(what string, err error) error {
		if err != nil {
			if errors.Is(err, ErrMetadataTooLarge) {
				return err
			}
			return fmt.Errorf("%w: %s: %v", ErrMalformedAdvisories, what, err)
		}
		return fmt.Errorf("%w: %s", ErrMalformedAdvisories, what)
	}
	if err := expectDelim(dec, '{'); err != nil {
		return feed, malformed("the feed is not an object", err)
	}
	sawAdvisories := false
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return feed, malformed("reading a key", err)
		}
		switch key {
		case "meta":
			if err := dec.Decode(&meta); err != nil {
				return feed, malformed("meta", err)
			}
		case "advisories":
			sawAdvisories = true
			if err := expectDelim(dec, '{'); err != nil {
				return feed, malformed("advisories is not an object", err)
			}
			for dec.More() {
				tok, err := dec.Token()
				if err != nil {
					return feed, malformed("reading a formula", err)
				}
				formula, _ := tok.(string)
				if err := expectDelim(dec, '['); err != nil {
					return feed, malformed(fmt.Sprintf("the records of %q are not a list", formula), err)
				}
				for dec.More() {
					var raw json.RawMessage
					if err := dec.Decode(&raw); err != nil {
						return feed, malformed(fmt.Sprintf("a record of %q", formula), err)
					}
					if err := record(formula, raw); err != nil {
						return feed, err
					}
				}
				if err := expectDelim(dec, ']'); err != nil {
					return feed, malformed(fmt.Sprintf("the records of %q", formula), err)
				}
			}
			if err := expectDelim(dec, '}'); err != nil {
				return feed, malformed("advisories", err)
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return feed, malformed(fmt.Sprintf("%v", key), err)
			}
		}
	}
	if err := expectDelim(dec, '}'); err != nil {
		return feed, malformed("the feed", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return feed, malformed("data after the feed", err)
	}
	if err := flush(); err != nil {
		return feed, err
	}
	switch {
	case !sawAdvisories:
		return feed, malformed("no advisories", nil)
	case meta == nil || meta.Count == nil:
		return feed, malformed("no meta.count", nil)
	case *meta.Count != feed.count:
		return feed, malformed(fmt.Sprintf("meta.count is %d, but the feed holds %d records", *meta.Count, feed.count), nil)
	case feed.skipped > max(minSkips, feed.count/100):
		return feed, malformed(fmt.Sprintf("%d of %d records could not be read", feed.skipped, feed.count), nil)
	}
	return feed, nil
}

// namesOnly reports whether v has packages, and every one is formula in
// Homebrew, so the feed cannot speak for another ecosystem or formula.
func namesOnly(v osv.Vulnerability, formula string) bool {
	if !ValidFormula(formula) || len(v.Affected) == 0 {
		return false
	}
	for _, a := range v.Affected {
		if a.Package.Ecosystem != OSVFamily || a.Package.Name != formula {
			return false
		}
	}
	return true
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return fmt.Errorf("got %v, want %v", tok, want)
	}
	return nil
}
