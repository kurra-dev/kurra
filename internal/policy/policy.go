// Package policy defines the decision a gate reaches about an artifact, the
// verdict that carries it, and the names of the gates.
package policy

import "slices"

// Decision is the outcome of a gate's check of an artifact.
type Decision int

const (
	// Allow means the artifact may be cached and served.
	Allow Decision = iota
	// Warn means the artifact is served, flagged as suspicious; only a gate
	// that cannot be certain (name reputation) gives it.
	Warn
	// Block means the artifact must not be cached or served.
	Block
)

func (d Decision) String() string {
	switch d {
	case Allow:
		return "allow"
	case Warn:
		return "warn"
	case Block:
		return "block"
	default:
		return "unknown"
	}
}

// SourceManual/SourceAutomated/SourceAllow are the three values
// cache.BlocklistChecker's manual/automated composition sets on
// Verdict.Source — see its doc. Not an enum other checkers are
// expected to reuse; just the shared vocabulary for this one composition
// point.
const (
	SourceManual    = "manual"
	SourceAutomated = "automated"
	SourceAllow     = "allow"
)

// Verdict is the result of evaluating a policy, including why.
type Verdict struct {
	Decision Decision
	Reasons  []string
	// Source is a free-text, caller-defined label for what produced this
	// Verdict — e.g. cache.BlocklistChecker composing a manual override
	// with an automated checker sets "manual"/"automated"/"allow" so a
	// caller can tell "there's a real override row to clear" apart from
	// "an automated system decided this" apart from "nothing evaluated
	// this at all" (see internal/api's governanceStatus.Source and
	// the security advisories UI design's open question 3). Optional;
	// "" means the caller didn't set one — every checker other
	// than that composition leaves it unset.
	Source string
	// Gates names the checks that produced a non-allow Decision (the Gate*
	// constants), so a refusal can be attributed and indexed. Empty when
	// the checker did not say.
	Gates []string
	// References identifies what a check matched, such as advisory ids.
	References []string
	// DecidedBy is the user who set a manual decision; empty for an
	// automated one or when nobody is recorded.
	DecidedBy string
}

// Gate names, recorded with a refused artifact.
const (
	GateGovernance          = "governance"
	GateAdvisory            = "advisory"
	GateAdvisoryUnavailable = "advisory_unavailable"
	GateLicense             = "license"
	GateReputation          = "reputation"
	GateMinAge              = "min_age"
	GateSignature           = "signature"
	GateAttestation         = "attestation"
)

// Gates lists every gate name. It is the single list the blocked-artifact
// index and the API validate against; the database holds the value as free
// text, so adding a gate is a constant and an entry here, not a migration.
var Gates = []string{
	GateGovernance, GateAdvisory, GateAdvisoryUnavailable, GateLicense, GateReputation,
	GateMinAge, GateSignature, GateAttestation,
}

// ValidGate reports whether g is one of Gates.
func ValidGate(g string) bool { return slices.Contains(Gates, g) }
