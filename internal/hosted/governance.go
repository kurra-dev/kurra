// Package hosted is the seam between hosted-registry content paths
// (publish, read, delete) and the governance around them: policy checks,
// audit and usage metering. An ecosystem's hosted handlers call
// Governance instead of reaching for the audit log, the usage recorder or a
// scanner themselves, so every ecosystem reports the same events. Which
// checks a request asks for is decided in one place, ChecksFor, and Review is
// how a publish path turns the answer into proceed, refuse or retry later.
package hosted

import (
	"context"

	"github.com/kurra-dev/kurra/internal/registries"
)

// Operation is what a caller is about to do to hosted content.
type Operation string

const (
	// OpPublish is asked about by every hosted publish path, through Review.
	OpPublish Operation = "publish"
	// OpDelete is accepted by Decide but no delete path asks: a check that
	// fails closed on delete would stop an operator removing a malicious
	// package whenever the checker is down. A caller that ever asks must
	// treat an error as permission to proceed.
	OpDelete Operation = "delete"
)

// Check names a policy check a caller can opt into for an operation. Each
// is run by the Checker registered for it, if any; a check nobody
// registered is skipped and reported as such, never silently passed off as
// evaluated.
type Check string

const (
	CheckEcosystem Check = "ecosystem" // the tenant has the ecosystem switched on
	CheckScan      Check = "scan"      // vulnerability scan of the content
	CheckSBOM      Check = "sbom"      // SBOM presence or generation
	CheckLicense   Check = "license"   // license policy
	CheckQuota     Check = "quota"     // storage and publish quotas
	CheckAdvisory  Check = "advisory"  // known-bad-version advisories
	CheckTyposquat Check = "typosquat" // names confusable with popular ones
)

// Request describes an operation a caller wants a decision on, before
// doing it.
//
// A publish request is one accepted publish request that has reached the
// point of claiming a version, not one publish: an ecosystem that takes a
// version in several requests asks once per request (Maven per content file,
// PyPI per file, Docker per manifest, Terraform per module and per
// provider). The decision is made before the store reports a duplicate, so
// an identical re-push is evaluated again.
type Request struct {
	Registry registries.Registry
	// Operation is what is about to happen.
	Operation Operation
	Name      string
	Version   string
	// Size is the content size in bytes; 0 means unknown.
	Size int64
	// Actor is the authenticated identity making the request.
	Actor          string
	OrganizationID string
	// File names the file being published, for an ecosystem whose version
	// spans several; empty otherwise.
	File string
	// Digest is the hex sha256 of the content, once it has been read; empty
	// when not yet known.
	Digest string
	// Checks are the policy checks this request opts into, in the order to
	// run them (see ChecksFor). Empty asks for no checks.
	Checks []Check
}

// Decision is the outcome of Decide. The zero value is a refusal: a fake
// that allows must set Allowed.
type Decision struct {
	Allowed bool
	// Check is the check that refused, and Reason says why. Both are empty
	// when Allowed.
	Check  Check
	Reason string
	// Skipped lists requested checks no Checker was registered for.
	Skipped []Check
}

// Checker evaluates one policy check. It returns allowed=false with a
// reason to refuse the operation. An error means the check could not run;
// Decide returns it, which Review reports as Unavailable and never as a
// pass, so a broken scanner cannot let content through.
type Checker interface {
	Check(ctx context.Context, req Request) (allowed bool, reason string, err error)
}

// EventKind is what happened to hosted content or a hosted registry.
type EventKind string

const (
	// EventPublish: a version was published. Audited and metered as one
	// request with no bytes served.
	EventPublish EventKind = "publish"
	// EventRead: content was served from the registry. Metered as a
	// request that was a hit with the bytes served; not audited, like a
	// mirror fetch.
	EventRead EventKind = "read"
	// EventDelete: a version was removed. Audited only.
	EventDelete EventKind = "delete"
	// EventRegistryChange: a hosted registry itself changed (created,
	// removed, restored, purged, settings). Audited under Event.Action,
	// one of the registry actions in internal/audit.
	EventRegistryChange EventKind = "registry_change"
	// EventChange: content changed in a way that is neither a publish nor
	// a removal (deprecate, dist-tag). Audited under Event.Action, which is
	// required.
	EventChange EventKind = "change"
	// EventRefused: a write attempt that was refused or changed nothing
	// (missing permission, stale revision, unsupported operation).
	// Audited under Event.Action, or the refused-attempt action when empty;
	// the name may be empty when the request named none that could be read.
	EventRefused EventKind = "refused"
)

// Outcomes of an audited write.
const (
	OutcomeSuccess     = "success"
	OutcomeRefused     = "refused"     // not allowed: permission, license, validation
	OutcomeConflict    = "conflict"    // the content or revision changed under the caller
	OutcomeUnsupported = "unsupported" // the registry does not implement the operation
	OutcomeFailed      = "failed"      // an internal error
)

// Event reports something that already happened.
type Event struct {
	Kind     EventKind
	Registry registries.Registry
	// Actor is the authenticated identity, empty for a system action such
	// as retention.
	Actor          string
	OrganizationID string
	// Name and Version identify the content for publish, read and delete.
	Name    string
	Version string
	// Bytes is the content size: served bytes for a read, or the object's
	// size when the read was redirected to storage.
	Bytes int64
	// Redirected marks a read answered with a 307 to storage: its bytes
	// moved between storage and the client, not through kurra.
	Redirected bool
	// Action is the audit action of an EventRegistryChange, EventChange or
	// EventRefused.
	Action string
	// Outcome is how the write ended (the Outcome constants); empty is not
	// recorded.
	Outcome string
	// Metadata is the event's own context (snake_case keys: an operation,
	// an error, the versions or files it touched), merged into the audit
	// event's metadata alongside the registry, name, version and outcome.
	Metadata map[string]any
}

// Governance is what hosted content paths call.
type Governance interface {
	// Decide runs the request's opted-in checks and says whether to go
	// ahead. A non-nil error means no decision could be made and the
	// caller must not proceed. Callers go through Review rather than call
	// Decide directly.
	Decide(ctx context.Context, req Request) (Decision, error)
	// Report records an event. An error means the audit record could not
	// be written; metering failures are logged, not returned, as for
	// mirror fetches.
	Report(ctx context.Context, ev Event) error
}
