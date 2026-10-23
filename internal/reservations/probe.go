package reservations

import (
	"context"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// The guardrail against locking a public package out of a tenant: before an
// exact name is reserved or first published, the tenant's mirror upstreams
// are asked whether they already serve it. Publishing or reserving a public
// name makes every mirror of the tenant refuse it, which is rarely what the
// admin meant. Guardrail (guardrail.go) applies the answer; ecosystems
// provide the Probers.

// ProbeOutcome is what a Prober learned about a name.
type ProbeOutcome string

const (
	// ProbePublic: at least one mirror upstream serves the name, or, for
	// an upstream that could not be asked, the mirror's own cache holds a
	// record of it.
	ProbePublic ProbeOutcome = "public"
	// ProbeNotPublic: every mirror upstream answered and none has it, or
	// the tenant has no mirror to ask.
	ProbeNotPublic ProbeOutcome = "not_public"
	// ProbeUnavailable: an upstream could not be asked and the cache holds
	// no record of the name, and no upstream was found to serve it. The
	// guardrail fails open: the action goes ahead and a warning is
	// audited.
	ProbeUnavailable ProbeOutcome = "unavailable"
)

// MirrorRef identifies a mirror registry in a probe result.
type MirrorRef struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
}

// ProbeResult is a Prober's answer.
type ProbeResult struct {
	Outcome ProbeOutcome
	// Found are the mirrors whose upstream (or, when the upstream could not
	// be asked, whose own cache records) has the name.
	Found []MirrorRef
	// Failed are the mirrors whose upstream could not be asked. A failed
	// mirror with a cache record of the name is also in Found.
	Failed []MirrorRef
	// FromCache is true when a Found mirror was found through the cache
	// records because its upstream could not be asked.
	FromCache bool
}

// Prober asks the tenant's mirror upstreams, for one ecosystem, whether an
// exact name exists. Implementations are per ecosystem and read-only.
// organizationID is the tenant's organisation, which selects the
// private-network allowlist the upstream requests are checked against.
type Prober interface {
	Probe(ctx context.Context, organizationID, tenantID string, ecosystem ecosystem.Ecosystem, name string) (ProbeResult, error)
}

// NoProbe is the Prober of an ecosystem whose names cannot be asked of a
// mirror's upstream: it answers that nothing is public and sends no request.
// Registering it keeps the guardrail's warning for reserving a namespace or
// glob, which only warns, while an exact name is never refused.
type NoProbe struct{}

// Probe implements Prober.
func (NoProbe) Probe(context.Context, string, string, ecosystem.Ecosystem, string) (ProbeResult, error) {
	return ProbeResult{Outcome: ProbeNotPublic}, nil
}

// WarningKind classifies a guardrail warning, and is the suffix of its
// audit action.
type WarningKind string

const (
	// WarnProbeUnavailable: the probe could not be done; the action went
	// ahead.
	WarnProbeUnavailable WarningKind = "probe_unavailable"
	// WarnPublicName: an exact name that a mirror serves was reserved or
	// published under an override.
	WarnPublicName WarningKind = "public_name"
	// WarnPublicPrefix: a prefix reservation covers names a mirror serves.
	// Prefixes only warn; they are never refused.
	WarnPublicPrefix WarningKind = "public_prefix"
)

// Warning is what the guardrail reports, in the API response and the audit
// trail, when it lets an action through.
type Warning struct {
	Kind              WarningKind         `json:"kind"`
	Ecosystem         ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	Name              string              `json:"name"`
	MirrorRegistryIDs []string            `json:"mirror_registry_ids,omitempty"`
	Message           string              `json:"message"`
} //@name GuardrailWarning
