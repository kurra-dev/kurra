package osv

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrTooManyWithdrawals is a store refusing to withdraw more records at once
// than it was allowed to, which it leaves undone.
var ErrTooManyWithdrawals = errors.New("osv: too many records to withdraw")

// NoSummary stands in for the summary of an advisory whose source gave none.
const NoSummary = "No summary provided by the advisory source"

// SummaryOrDefault returns summary, or NoSummary when it is blank.
func SummaryOrDefault(summary string) string {
	if strings.TrimSpace(summary) == "" {
		return NoSummary
	}
	return summary
}

// AffectedRecord is one Store.FindAffecting result: an Affected entry
// paired with the identifying/decision-relevant fields of its parent
// Vulnerability — the shape a lookup caller (a generalized
// advisory.Resolver, enterprise/advisoryblock's Evaluator) actually
// needs, without forcing it to re-join back to the vulnerability itself.
type AffectedRecord struct {
	VulnerabilityID string
	Summary         string
	Severity        []Severity
	Aliases         []string
	// Upstream are the records VulnerabilityID is derived from.
	Upstream []string
	// DatabaseSpecific is the record's own database_specific (Affected
	// carries the package's): where Homebrew states how it matched the
	// record to the formula.
	DatabaseSpecific json.RawMessage
	// Published and Modified are zero when OSV gave none.
	Published time.Time
	Modified  time.Time
	// WithdrawnAt is the zero time for a live record. FindAffecting never
	// returns a withdrawn vulnerability's rows at all — see its doc — this
	// field exists so a caller can distinguish "actively affected" from
	// "was affected, since retracted" if it ever needs the latter for
	// historical/audit display.
	WithdrawnAt time.Time
	Affected    Affected
}

// SyncState is one OSV ecosystem's ingestion bookkeeping — see
// Store.GetSyncState/SetSyncState.
type SyncState struct {
	// Enabled gates whether osvingest.DeltaSyncCoordinatorWorker fans out
	// a delta-sync job for this ecosystem on its hourly tick. Disabling
	// stops further syncing without purging already-ingested rows.
	Enabled bool
	// KurraEcosystem is the registry.Adapter name this OSV ecosystem
	// maps to (see NormalizeEcosystem) — carried on SyncState rather
	// than re-derived on every read, since it's fixed at enable time.
	KurraEcosystem  string
	LastFullSyncAt  time.Time
	LastDeltaSyncAt time.Time
	// ModifiedCursor is the newest Vulnerability.Modified timestamp this
	// ecosystem has fully ingested — a delta sync only asks for rows
	// newer than this (see osvingest's DeltaSyncWorker).
	ModifiedCursor time.Time
	// LastCheckedAt is when a delta pass last looked at this ecosystem,
	// whether or not it found anything new. Zero when never.
	LastCheckedAt time.Time
	// BootstrapAttemptedAt and BootstrapFailures track an initial load that
	// has not yet succeeded, so a caller can back off between attempts.
	BootstrapAttemptedAt time.Time
	BootstrapFailures    int
}

// SyncProgress is a field-scoped sync-state update: only non-nil fields are
// written. Timestamps and the cursor never move backwards; BootstrapAttemptedAt
// and BootstrapFailures are set exactly as given (a zero attempt time clears
// it), so a success can reset them.
type SyncProgress struct {
	LastFullSyncAt       *time.Time
	LastDeltaSyncAt      *time.Time
	ModifiedCursor       *time.Time
	LastCheckedAt        *time.Time
	BootstrapAttemptedAt *time.Time
	BootstrapFailures    *int
}

// Store is the OSV ingestion engine's persistence boundary — see the
// postgres subpackage for the implementation against
// osv_vulnerabilities/osv_affected_packages/osv_ecosystem_sync_state
// (internal/db/migrations). Deliberately not tenant-scoped: an OSV
// record is the same fact for every tenant, same considered exception
// internal/advisory.Store's npm_advisory_cache already documents.
type Store interface {
	// Upsert writes one Vulnerability, replacing whatever was stored for
	// this ID before (its own affected-package rows included) — OSV
	// records are corrected/updated in place by upstream, they don't
	// accumulate history. Called for every entry during a bootstrap and
	// every changed ID during a delta sync; safe to call repeatedly with
	// the same Vulnerability (a no-op write), which is what makes a
	// whole-job retry after a partial failure safe (see
	// the OSV ingestion design §9).
	Upsert(ctx context.Context, v Vulnerability) error

	// UpsertBatch writes many Vulnerabilities with Upsert's replace
	// semantics. Duplicate ids within vs collapse to the highest Modified.
	// Rows are written in id order so concurrent batches lock in one order.
	// An input too large for one statement is split, each part its own
	// transaction.
	UpsertBatch(ctx context.Context, vs []Vulnerability) error

	// AliasesByID returns the aliases of each non-withdrawn vulnerability
	// among ids. Unknown and withdrawn ids are absent from the result.
	AliasesByID(ctx context.Context, ids []string) (map[string][]string, error)

	// FindAffecting returns every non-withdrawn Vulnerability's Affected
	// entry naming (kurraEcosystem, packageName) exactly — the hot-path
	// lookup a pull-through request's advisory check calls. kurraEcosystem
	// is kurra's own adapter name (e.g. "npm"), not OSV's — callers never
	// need to know OSV's own ecosystem string.
	FindAffecting(ctx context.Context, kurraEcosystem, packageName string) ([]AffectedRecord, error)

	// GetSyncState resolves osvEcosystem's (OSV's own ecosystem string,
	// e.g. "npm") ingestion bookkeeping. ok is false when this ecosystem
	// has never been enabled — a plain miss, not an error.
	GetSyncState(ctx context.Context, osvEcosystem string) (SyncState, bool, error)

	// SetSyncState upserts osvEcosystem's bookkeeping row — a full
	// overwrite of every field in state, not a merge. A caller that only
	// wants to change one field (e.g. flipping Enabled off without
	// touching the sync cursors) must GetSyncState first and carry the
	// rest through, the same read-modify-write posture advisory.Store.Set
	// puts on its own callers.
	SetSyncState(ctx context.Context, osvEcosystem string, state SyncState) error

	// EnableEcosystem turns osvEcosystem on, creating its row if needed, and
	// reports whether anything changed. It never touches the cursors, and
	// concurrent callers see exactly one change.
	EnableEcosystem(ctx context.Context, osvEcosystem, kurraEcosystem string) (changed bool, err error)

	// DisableEcosystem turns osvEcosystem off without touching any other
	// field, and reports whether it was enabled.
	DisableEcosystem(ctx context.Context, osvEcosystem string) (changed bool, err error)

	// RecordSync writes only the fields set in p, so a concurrent writer's
	// Enabled or progress is never overwritten with a stale value.
	RecordSync(ctx context.Context, osvEcosystem string, p SyncProgress) error

	// ListEnabledEcosystems returns every OSV ecosystem string with
	// Enabled = true — DeltaSyncCoordinatorWorker's whole fan-out source.
	ListEnabledEcosystems(ctx context.Context) ([]string, error)
}

// FamilyFinder reads the records of an OSV family no kurra ecosystem maps to
// (Wolfi, Bitnami), which FindAffecting never returns. A Store may implement
// it; callers check with a type assertion.
type FamilyFinder interface {
	// FindAffectingInFamily returns every non-withdrawn Affected entry whose
	// ecosystem is family, with or without a release ("Wolfi",
	// "Bitnami:..."), naming lookupName. A family kurra maps is never matched:
	// FindAffecting reads those.
	FindAffectingInFamily(ctx context.Context, family, lookupName string) ([]AffectedRecord, error)
}

// LiveCounter reports how many non-withdrawn records the store holds. A Store
// may implement it; callers check with a type assertion.
type LiveCounter interface {
	CountLive(ctx context.Context) (int, error)
}
