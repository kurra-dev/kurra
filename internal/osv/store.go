package osv

import (
	"context"
	"strings"
	"time"
)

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
	// Enabled gates whether DeltaSyncCoordinatorWorker (enterprise/
	// osvingest) fans out a delta-sync job for this ecosystem on its
	// hourly tick. Disabling stops further syncing without purging
	// already-ingested rows — see
	// the OSV ingestion design §11.
	Enabled bool
	// KurraEcosystem is the registry.Adapter name this OSV ecosystem
	// maps to (see NormalizeEcosystem) — carried on SyncState rather
	// than re-derived on every read, since it's fixed at enable time.
	KurraEcosystem  string
	LastFullSyncAt  time.Time
	LastDeltaSyncAt time.Time
	// ModifiedCursor is the newest Vulnerability.Modified timestamp this
	// ecosystem has fully ingested — a delta sync only asks for rows
	// newer than this (see enterprise/osvingest's DeltaSyncWorker).
	ModifiedCursor time.Time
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

	// ListEnabledEcosystems returns every OSV ecosystem string with
	// Enabled = true — DeltaSyncCoordinatorWorker's whole fan-out source.
	ListEnabledEcosystems(ctx context.Context) ([]string, error)
}
