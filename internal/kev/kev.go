// Package kev keeps a local copy of CISA's Known Exploited Vulnerabilities
// (KEV) catalogue: a River job (SyncWorker) downloads, validates and applies
// it, and API handlers read entries by CVE id from a Reader.
//
// The catalogue is global, not tenant-scoped: whether a CVE is exploited is
// the same fact for every tenant. It is display-only; nothing in the proxy
// path reads it.
package kev

import (
	"context"
	"errors"
	"time"
)

const (
	// CurrentURL is the catalogue's JSON feed.
	CurrentURL = "https://www.cisa.gov/sites/default/files/feeds/known_exploited_vulnerabilities.json"

	// SyncInterval is how often the sync job runs. Every run applies the whole
	// catalogue, which is about 200 KB compressed, so the cadence costs little.
	SyncInterval = 4 * time.Hour

	// MaxBodyBytes bounds the decoded catalogue; the real one is under 2 MB.
	MaxBodyBytes = 8 << 20

	// MaxReferences is the most reference links kept per entry.
	MaxReferences = 5
)

// A catalogue that must not be applied. All three are deterministic, so a
// retry would only download the same catalogue again: the worker records the
// failure and cancels the job.
var (
	// ErrEmptyCatalogue is a catalogue with no usable entry. Applying it would
	// delete every stored entry.
	ErrEmptyCatalogue = errors.New("kev: catalogue has no entries")
	// ErrRemovalCap is a catalogue that would delete more stored entries than
	// a correction plausibly does.
	ErrRemovalCap = errors.New("kev: catalogue would remove too many entries")
	// ErrTooManySkipped is a catalogue with too many entries that failed
	// validation to be trusted.
	ErrTooManySkipped = errors.New("kev: too many entries failed validation")
)

// Entry is one catalogue entry, normalised and sanitised.
type Entry struct {
	// CVE is upper-case and a valid CVE id.
	CVE               string
	VendorProject     string
	Product           string
	VulnerabilityName string
	RequiredAction    string
	// DateAdded is when CISA listed the CVE, midnight UTC.
	DateAdded time.Time
	// DueDate is CISA's remediation due date for US federal agencies; nil when
	// the catalogue gave none.
	DueDate         *time.Time
	KnownRansomware bool
	// ReferenceURLs are the https links found in the entry's notes; never nil.
	ReferenceURLs []string
}

// Feed is a validated catalogue, ready to apply.
type Feed struct {
	// DateReleased is the catalogue's release time, truncated to the
	// microsecond the database stores.
	DateReleased   time.Time
	CatalogVersion string
	// DeclaredCount is the catalogue's own count and Total the entries
	// actually seen; the worker warns when they differ.
	DeclaredCount, Total int
	Entries              []Entry
	// Present is every valid CVE id in the catalogue, including entries
	// skipped for another bad field: those must not be deleted.
	Present []string
	// Skipped counts entries dropped by validation. Any skip disables the
	// delete and the removal cap for the run, and the worker warns.
	Skipped int
}

// State is the sync bookkeeping.
type State struct {
	// DateReleased is zero until a catalogue has been applied.
	DateReleased  time.Time
	RowCount      int
	LastSuccessAt time.Time
	// LastAttemptAt is zero until a run has started.
	LastAttemptAt time.Time
	LastError     string
}

// ApplyResult reports what Store.Apply did.
type ApplyResult struct {
	// Added counts entries not stored before; Absent counts stored ids the
	// catalogue no longer lists. Absent is not "deleted": a run that skipped an
	// entry suppresses the delete.
	Added, Absent int
	// Deleted is how many rows the delete removed.
	Deleted int
	// AddedIDs and AbsentIDs are the ids behind the counts, capped for logging.
	AddedIDs, AbsentIDs []string
	// Changed is how many rows the upsert wrote, new or different.
	Changed int
	// OlderCatalogue is set when the incoming catalogue was older than the
	// applied one: nothing was applied and a success was recorded.
	OlderCatalogue bool
}

// Reader is the read side the API uses.
type Reader interface {
	// Lookup returns the entry of each CVE among cveIDs that is on the
	// catalogue. Ids not on it are absent from the result.
	Lookup(ctx context.Context, cveIDs []string) (map[string]Entry, error)
	// GetState returns the sync state. A store never synced, or whose state
	// row is missing, returns the zero State.
	GetState(ctx context.Context) (State, error)
}

// Store persists the catalogue and its sync state.
type Store interface {
	Reader
	// Apply writes a validated catalogue and the sync state in one
	// transaction; see the implementation for the order of its steps.
	Apply(ctx context.Context, feed Feed, now time.Time) (ApplyResult, error)
	// RecordAttempt stamps last_attempt_at.
	RecordAttempt(ctx context.Context, at time.Time) error
	// RecordFailure stamps last_attempt_at and keeps a truncated message.
	RecordFailure(ctx context.Context, at time.Time, message string) error
}
