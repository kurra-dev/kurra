package reservations

import "context"

// The guardrail against locking a public package out of a tenant: before an
// exact name is reserved or first published, the tenant's mirror upstreams
// are asked whether they already serve it. Publishing or reserving a public
// name makes every mirror of the tenant refuse it, which is rarely what the
// admin meant.
//
// Only the seam exists so far: ecosystems provide Probers, and nothing
// calls one yet.

// ProbeOutcome is what a Prober learned about a name.
type ProbeOutcome string

const (
	// ProbePublic: at least one mirror upstream serves the name.
	ProbePublic ProbeOutcome = "public"
	// ProbeNotPublic: every mirror upstream answered and none has it.
	ProbeNotPublic ProbeOutcome = "not_public"
	// ProbeUnavailable: no upstream could be asked and the cache holds no
	// record of the name. The guardrail fails open: the action goes ahead
	// and a warning is audited.
	ProbeUnavailable ProbeOutcome = "unavailable"
)

// ProbeResult is a Prober's answer.
type ProbeResult struct {
	Outcome ProbeOutcome
	// MirrorRegistryIDs are the mirrors whose upstream (or whose own cache
	// records, when the upstream was unreachable) has the name.
	MirrorRegistryIDs []string
	// FromCache is true when the answer came from the mirror's own cache
	// records because its upstream could not be asked.
	FromCache bool
}

// Prober asks the tenant's mirror upstreams, for one ecosystem, whether an
// exact name exists. Implementations are per ecosystem and read-only.
type Prober interface {
	Probe(ctx context.Context, tenantID, ecosystem, name string) (ProbeResult, error)
}

// WarningKind classifies a guardrail warning, and is the suffix of its
// audit action.
type WarningKind string

const (
	// WarnProbeUnavailable: the probe could not be done; the action went
	// ahead.
	WarnProbeUnavailable WarningKind = "probe_unavailable"
	// WarnPublicName: an exact name that a mirror serves was reserved or
	// published with an override.
	WarnPublicName WarningKind = "public_name"
	// WarnPublicPrefix: a prefix reservation covers names a mirror serves.
	// Prefixes only warn; they are never refused.
	WarnPublicPrefix WarningKind = "public_prefix"
)

// Warning is what the guardrail reports, in the API response and the audit
// trail, when it lets an action through.
type Warning struct {
	Kind              WarningKind `json:"kind"`
	Ecosystem         string      `json:"ecosystem"`
	Name              string      `json:"name"`
	MirrorRegistryIDs []string    `json:"mirror_registry_ids,omitempty"`
	Message           string      `json:"message"`
} //@name GuardrailWarning
