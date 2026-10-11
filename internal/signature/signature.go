// Package signature judges each cached file against what its upstream
// registry publishes (a signature over metadata, such as npm's
// dist.signatures, or a checksum log, such as Go's) and records what it found.
// Recording is part of every build and never refuses a pull; acting on a record
// is the enterprise upstream verification policy.
package signature

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// State is what verifying one file found.
type State = registry.VerificationState

const (
	// StateVerified: what the upstream published vouches for the file.
	StateVerified = registry.VerificationVerified
	// StateUnsigned: the upstream published nothing to check the file against.
	StateUnsigned = registry.VerificationUnsigned
	// StateInvalid: the upstream published something and the file does not match it.
	StateInvalid = registry.VerificationInvalid
	// StateUnverifiable: what the file is checked against could not be read, so
	// nothing could be judged.
	StateUnverifiable = registry.VerificationUnverifiable
	// StateNotApplicable: an upstream that publishes nothing to check, by
	// design, such as a private registry.
	StateNotApplicable = registry.VerificationNotApplicable
)

// Record is what verifying one cached file found.
type Record struct {
	State State
	// Scheme says what was compared: registry.SchemeSignature,
	// registry.SchemeChecksumDatabase or registry.SchemeAttestation. Empty in a record kept before schemes
	// existed, which was always a signature.
	Scheme     string
	KeyID      string
	Reason     string
	VerifiedAt time.Time
	// Provenance is where a verified attestation says the file was built.
	Provenance *registry.Provenance
}

// RecordOf is the record for verification v, made at.
func RecordOf(v registry.Verification, at time.Time) Record {
	return Record{State: v.State, Scheme: v.Scheme, KeyID: v.KeyID, Reason: v.Reason, VerifiedAt: at, Provenance: v.Provenance}
}

// Passes reports whether the record gives a signature policy no reason to
// refuse the file.
func (r Record) Passes() bool {
	return r.State == StateVerified || r.State == StateNotApplicable
}

// Source is what verifying one artifact reads, through the gateway's rate
// limits, backoff and the tenant's upstream credential.
type Source interface {
	// Signed returns the message the upstream signed for the artifact and
	// the signatures it attached, from the same document the artifact's
	// digest is read from.
	Signed(ctx context.Context) (registry.SignedVersion, error)
	// Keys fetches the upstream's published verification keys.
	Keys(ctx context.Context) ([]registry.SigningKey, error)
	// KeysExpected reports whether the upstream is known to publish keys,
	// as the public registry does, so an answer that it has none is a
	// failure rather than a private registry that signs nothing.
	KeysExpected() bool
	// ReleasedAt is the version's upstream publish time, if known.
	ReleasedAt(ctx context.Context) (time.Time, bool)
}

// Scope names whose keys and records a verification belongs to.
type Scope struct {
	TenantID string
	// RegistryID is the mirror registry; empty keeps the keys in memory
	// only.
	RegistryID string
}

// Store keeps records and upstream keys across restarts. Records live on the
// cached file's catalog row, so they go with it.
type Store interface {
	// Get returns the record judged against the file's current bytes. ok is
	// false when none was recorded, or the file was replaced since.
	Get(ctx context.Context, tenantID, storageKey string) (rec Record, ok bool, err error)
	// Put records rec against the file's current bytes. A file with no
	// catalog row is left alone: nothing is recorded for it.
	Put(ctx context.Context, tenantID, storageKey string, rec Record) error
	// GetAttestation and PutAttestation are Get and Put for the build
	// attestation record, a second record a file can have beside its first.
	GetAttestation(ctx context.Context, tenantID, storageKey string) (rec Record, ok bool, err error)
	PutAttestation(ctx context.Context, tenantID, storageKey string, rec Record) error
	// Keys returns the keys last stored for the registry.
	Keys(ctx context.Context, tenantID, registryID string) (keys []registry.SigningKey, fetchedAt time.Time, ok bool, err error)
	// PutKeys stores the keys the registry's upstream published.
	PutKeys(ctx context.Context, tenantID, registryID string, keys []registry.SigningKey, fetchedAt time.Time) error
}
