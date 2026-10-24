// Package epss keeps a local copy of the FIRST.org EPSS (Exploit Prediction
// Scoring System) scores: the daily feed is downloaded, validated and applied
// by a River job (SyncWorker), and API handlers read scores by CVE id from
// the Store.
//
// The scores are global, not tenant-scoped: a CVE's exploit probability is
// the same fact for every tenant. They are display-only; nothing in the proxy
// path reads them.
package epss

import (
	"context"
	"iter"
	"regexp"
	"slices"
	"strings"
	"time"
)

// SyncInterval is how often the sync job runs. The worker finishes without
// downloading when the feed's date has not advanced, so the extra ticks are
// nearly free and a failed run is retried within hours.
const SyncInterval = 6 * time.Hour

// Score is one CVE's EPSS reading: the probability of exploitation activity in
// the next 30 days, and the share of scored CVEs with an equal or lower score.
type Score struct {
	CVE         string
	Probability float64
	Percentile  float64
	// ScoreDate is the feed date this score came from.
	ScoreDate time.Time
}

// Tier is a kurra-defined band of exploit likelihood on an ordinal scale
// whose names follow the NIST SP 800-30 likelihood vocabulary. The values
// are probabilities of exploitation in the next 30 days, not NIST's
// qualitative descriptions. The thresholds are kurra's own choice, not
// FIRST's, and the scale answers "how likely", not "how bad" (that is CVSS
// severity). The cut points can need revisiting when FIRST changes the model.
type Tier string

const (
	TierVeryHigh Tier = "very_high" // 90% or more
	TierHigh     Tier = "high"      // 50% to under 90%
	TierModerate Tier = "moderate"  // 20% to under 50%
	TierLow      Tier = "low"       // 5% to under 20%
	TierVeryLow  Tier = "very_low"  // under 5%
)

// Tier lower bounds on the probability, inclusive.
const (
	veryHighMin = 0.90
	highMin     = 0.50
	moderateMin = 0.20
	lowMin      = 0.05
)

// Classify returns the tier of probability. Only the probability decides;
// the percentile is shown to people but never classifies.
func Classify(probability float64) Tier {
	switch {
	case probability >= veryHighMin:
		return TierVeryHigh
	case probability >= highMin:
		return TierHigh
	case probability >= moderateMin:
		return TierModerate
	case probability >= lowMin:
		return TierLow
	}
	return TierVeryLow
}

var cvePattern = regexp.MustCompile(`^CVE-\d{4}-\d{4,}$`)

// CVEIDs returns the CVE ids among id and aliases: upper-cased, deduplicated,
// in first-seen order. Callers pass an advisory's own id as well as its
// aliases, since an alias list leaves the primary id out.
func CVEIDs(id string, aliases []string) []string {
	var out []string
	for _, v := range append([]string{id}, aliases...) {
		v = strings.ToUpper(strings.TrimSpace(v))
		if cvePattern.MatchString(v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// Row is one feed line.
type Row struct {
	CVE         string
	Probability float64
	Percentile  float64
}

// Header is the feed's first line.
type Header struct {
	ModelVersion string
	// ScoreDate is the date the scores were computed for, midnight UTC.
	ScoreDate time.Time
}

// State is the sync bookkeeping: what was last applied and how recent runs
// went.
type State struct {
	// ScoreDate is the date of the last applied feed; zero before the first sync.
	ScoreDate     time.Time
	ModelVersion  string
	RowCount      int
	LastSuccessAt time.Time
	// LastAttemptAt is zero until a run has started.
	LastAttemptAt       time.Time
	ConsecutiveFailures int
	LastError           string
}

// ApplyResult reports what Store.Apply did.
type ApplyResult struct {
	// Skipped is set when the apply did not run: another run held the lock
	// (LockHeld), or the date gate no longer held once the lock was taken.
	Skipped  bool
	LockHeld bool
	// Rows is how many feed rows were read, Changed how many were written,
	// Duplicates how many repeated a CVE already in the same batch.
	Rows       int
	Changed    int
	Duplicates int
}

// Store persists scores and sync state.
type Store interface {
	// Apply writes a validated feed and the sync state in one transaction. It
	// takes a transactional advisory lock and re-checks the freshness gate
	// under it (Gate), so concurrent runs apply at most once. rows may be
	// consumed only once; an error from it aborts and rolls back.
	Apply(ctx context.Context, feed Header, force bool, rows iter.Seq2[Row, error]) (ApplyResult, error)

	// Lookup returns the score of each CVE among cveIDs the feed has scored.
	// Unscored ids are absent from the result.
	Lookup(ctx context.Context, cveIDs []string) (map[string]Score, error)

	// GetState returns the sync state. A store never synced returns the zero State.
	GetState(ctx context.Context) (State, error)

	// ScoredCount is how many CVEs the table holds right now.
	ScoredCount(ctx context.Context) (int, error)

	// RecordAttempt stamps last_attempt_at.
	RecordAttempt(ctx context.Context, at time.Time) error

	// RecordNoop marks a run that found nothing newer than what is applied as
	// a success: it stamps last_success_at and clears the failure count.
	RecordNoop(ctx context.Context, at time.Time) error

	// RecordFailure bumps the failure count and keeps a truncated message.
	RecordFailure(ctx context.Context, at time.Time, message string) error
}

// rowFloorShare is the share of the previous row count below which a feed is
// taken to be truncated.
const rowFloorShare = 0.5

// RowFloor is the smallest acceptable row count after a run that applied
// previous rows; zero when there was no previous run.
func RowFloor(previous int) int {
	return int(float64(previous) * rowFloorShare)
}

// Gate reports whether a feed dated feedDate is worth applying. It is when the
// date is later than the applied one, the table is under the row floor (an
// emptied or restored table refills from any feed), or force is set. scored
// counts the table's rows and is only called when the date alone cannot decide.
func Gate(state State, feedDate time.Time, force bool, scored func() (int, error)) (bool, error) {
	if force || state.ScoreDate.IsZero() || feedDate.After(state.ScoreDate) {
		return true, nil
	}
	n, err := scored()
	if err != nil {
		return false, err
	}
	return n < RowFloor(state.RowCount), nil
}
