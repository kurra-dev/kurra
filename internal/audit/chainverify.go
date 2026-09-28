package audit

import "context"

// VerifyChainResult is one hash chain's VerifyChain outcome — see
// ChainVerifier's doc. Lives here (not internal/audit/postgres, the only
// current implementer) so a caller outside that package — the audit
// export handlers, in particular — can hold the result without importing
// a postgres-specific package for what's really just data.
type VerifyChainResult struct {
	// ChainColumn/ChainValue name the chain checked — "tenant_id"/a
	// tenant id, or "organization_id"/an organization id (empty value
	// for the system chain: no tenant, no organization).
	ChainColumn, ChainValue string
	// RowsChecked is every row this chain has, chained or not.
	RowsChecked int
	// RowsUnchained counts the leading run of legacy rows recorded
	// before hash chaining existed (prev_hash and hash both "") — the
	// documented cutover point, never itself a tamper finding.
	RowsUnchained int
	// FirstBadSeq is the seq of the first row whose stored hash doesn't
	// match what's independently recomputed from its own content plus
	// the previous row's hash — 0 when the whole chain verifies clean.
	FirstBadSeq int64
	// FirstBadReason describes FirstBadSeq's mismatch — empty when
	// FirstBadSeq is 0.
	FirstBadReason string
}

// OK reports whether this chain verified clean — no row's stored hash
// disagreed with an independent recomputation.
func (r VerifyChainResult) OK() bool { return r.FirstBadSeq == 0 }

// ChainVerifier is a separate, optional interface a Store backend can
// implement to support independent hash-chain tamper-evidence
// verification — the same "structural, feature-detected" shape
// storage.Presigner uses rather than growing every Store implementation
// with a method only one backend can actually satisfy.
// internal/audit/postgres.Store is the only implementer today.
//
// Security-audit Finding 5 (2026-09-28): VerifyChain existed
// (internal/audit/postgres) but was never called by anything except the
// standalone cmd/auditverify CLI — a real, DB-level-tamper-evident hash
// chain that nothing in the running server ever actually checked. A
// hash chain nothing calls isn't detecting anything; see
// enterprise/auditexport's use of this interface (requireChainVerified)
// for the fix — an export, which this package's own doc already calls
// "the real chain-of-custody artifact," now verifies before streaming
// rather than trusting the DB-level insert-only trigger alone to have
// been sufficient.
type ChainVerifier interface {
	// VerifyChain walks one hash chain — tenantID when non-empty, else
	// organizationID (pass both empty for the system chain) — in seq
	// order, recomputing each row's hash independently and comparing
	// against what's stored. See internal/audit/postgres.Store.VerifyChain's
	// own doc for the full algorithm.
	VerifyChain(ctx context.Context, tenantID, organizationID string) (VerifyChainResult, error)
}
