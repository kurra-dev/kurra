// Package artifactgovernance is manual admin control over an artifact's
// availability — "denylist" (policy.Block) and explicit allow exceptions
// (policy.Allow) — behind cache.BlocklistChecker (kurra repo). It decides
// from an admin's override alone, never from the artifact's bytes.
package artifactgovernance

import (
	"context"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Override is one manually-set governance decision. Version empty means
// every version of (Ecosystem, Name) is covered — a row with an exact
// version takes precedence over one, see Store.GetOverride.
type Override struct {
	Ecosystem string
	Name      string
	Version   string
	Decision  policy.Decision // policy.Allow or policy.Block
	Reason    string
	SetBy     string // tenancy.User.ID; empty if not attributed
	SetByName string // display name (the user's email) of SetBy; filled by list reads only, empty if unattributed or unknown
	SetAt     time.Time

	// Scope limits an allow override (an exception) to one gate's refusals:
	// ScopeAll (the default) or a policy.Gate* name in Scopes.
	Scope string
	// AcceptedAdvisoryIDs limits an advisory-scoped exception to these
	// advisories; a refusal matching any other advisory still applies.
	// Empty accepts every advisory.
	AcceptedAdvisoryIDs []string
	// ExpiresAt ends the override; nil never expires. An expired override
	// is ignored.
	ExpiresAt *time.Time

	// Barred lists the gates this exception may not waive because the
	// organization requires them. It is set when the override is read for
	// evaluation (see GuardedStore) and is never stored.
	Barred []string
}

// ScopeAll is an override that applies to every automated gate.
const ScopeAll = "all"

// Scopes lists the values Override.Scope accepts.
var Scopes = []string{ScopeAll, policy.GateAdvisory, policy.GateLicense, policy.GateMinAge, policy.GateReputation, policy.GateSignature, policy.GateAttestation}

// Covers reports whether allow override o waives every refusal by gate,
// whatever it matched. An advisory exception limited to accepted advisories
// does not: use Excepts with the refusal.
func (o Override) Covers(gate string) bool {
	if o.Decision != policy.Allow || slices.Contains(o.Barred, gate) {
		return false
	}
	if o.Scope == "" || o.Scope == ScopeAll {
		return true
	}
	return o.Scope == gate && (gate != policy.GateAdvisory || len(o.AcceptedAdvisoryIDs) == 0)
}

// WithVersion is art with its version read from its file name when it has
// none, for the ecosystems (npm, PyPI, RubyGems) that carry it nowhere else.
// A decision scoped to one version matches by that version, so every lookup of
// a decision starts here.
func WithVersion(art registry.Artifact) registry.Artifact {
	if art.Version == "" {
		if v, ok := fileversion.Of(art.Ecosystem, art.Name, art.Path); ok {
			art.Version = v
		}
	}
	return art
}

// ExceptionFor looks up the unexpired allow override covering gate for art,
// recovering its version from its file name first.
func ExceptionFor(ctx context.Context, store Store, tenantID string, art registry.Artifact, gate string) (Override, bool, error) {
	o, found, err := store.GetOverride(ctx, tenantID, WithVersion(art))
	if err != nil || !found || !o.Covers(gate) {
		return Override{}, false, err
	}
	return o, true, nil
}

// Excepts reports whether allow override o waives verdict v, an automated
// gate's refusal. An advisory refusal is waived only when every advisory it
// matched was accepted.
func (o Override) Excepts(v policy.Verdict) bool {
	if o.Decision != policy.Allow || v.Decision == policy.Allow {
		return false
	}
	if len(o.Barred) > 0 {
		// A refusal that names no gate cannot be told apart from a barred one.
		if len(v.Gates) == 0 || slices.ContainsFunc(v.Gates, func(g string) bool { return slices.Contains(o.Barred, g) }) {
			return false
		}
	}
	if o.Scope == "" || o.Scope == ScopeAll {
		return true
	}
	if !slices.Contains(v.Gates, o.Scope) {
		return false
	}
	if o.Scope != policy.GateAdvisory || len(o.AcceptedAdvisoryIDs) == 0 {
		return true
	}
	if len(v.References) == 0 {
		return false
	}
	for _, ref := range v.References {
		if !slices.Contains(o.AcceptedAdvisoryIDs, ref) {
			return false
		}
	}
	return true
}

// Gates lists the refusal gates o waives, for marking indexed refusals.
func (o Override) Gates() []string {
	gates := []string{o.Scope}
	if o.Scope == "" || o.Scope == ScopeAll {
		gates = []string{
			policy.GateAdvisory, policy.GateAdvisoryUnavailable, policy.GateLicense, policy.GateGovernance,
			policy.GateMinAge, policy.GateReputation, policy.GateSignature, policy.GateAttestation,
		}
	}
	return slices.DeleteFunc(gates, func(g string) bool { return slices.Contains(o.Barred, g) })
}

// Sort keys for ListFilter.Sort.
const (
	SortSetAt = "set_at"
	SortName  = "name"
)

// SetByAutomated in ListFilter.SetBy selects overrides nobody set (set_by
// NULL, e.g. an advisory-driven row).
const SetByAutomated = "automated"

// ListFilter narrows and orders ListOverridesPage. The zero value is every
// row, newest set_at first, unpaged.
type ListFilter struct {
	Decisions  []policy.Decision
	Ecosystems []string
	Query      string   // case-insensitive substring of name or reason
	SetBy      []string // user ids, and/or SetByAutomated
	Sort       string   // SortSetAt (default) or SortName
	Desc       bool
	Cursor     string // opaque keyset cursor from a prior Page.NextCursor
	Limit      int    // 0 = no limit (every match)
}

// Page is one ListOverridesPage result. Total counts every row matching
// the filters, independent of Cursor and Limit.
type Page struct {
	Rows       []Override
	NextCursor string
	HasMore    bool
	Total      int
}

// BatchOp is one entry of Store.ApplyBatch: set the override (Override)
// or, with Clear, remove the row identified by Ecosystem/Name/Version.
type BatchOp struct {
	Clear    bool
	Override Override
}

// Store persists manual governance overrides.
type Store interface {
	// SetOverride upserts the (tenant, ecosystem, name, version) row —
	// re-setting an existing override replaces its decision/reason/
	// set_by/set_at rather than erroring.
	SetOverride(ctx context.Context, tenantID string, o Override) (Override, error)
	// ClearOverride removes one override. version "" clears the
	// whole-name row, not every version-specific row underneath it —
	// callers clear each row they set.
	ClearOverride(ctx context.Context, tenantID, ecosystem, name, version string) error
	ListOverrides(ctx context.Context, tenantID string) ([]Override, error)
	// ListOverridesPage is the filtered, sorted, keyset-paged list; rows
	// carry SetByName. pagination.ErrInvalidCursor for a bad cursor.
	ListOverridesPage(ctx context.Context, tenantID string, f ListFilter) (Page, error)
	// ApplyBatch applies every op in one transaction: all or nothing. It
	// returns the stored override of each set op, in order (zero value
	// for a clear op). Clearing a row that does not exist is not an error.
	ApplyBatch(ctx context.Context, tenantID string, ops []BatchOp) ([]Override, error)
	// GetOverride resolves art's effective override, if any.
	GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (Override, bool, error)
}

// Checker implements cache.BlocklistChecker (structurally — matching its
// method signature, no import of internal/cache needed, same posture as
// upstreamaccess.Checker and api.UpstreamAccessChecker).
type Checker struct {
	Store Store
}

// Check reports art's current manual governance verdict for principal's
// tenant: policy.Allow when no override is set for art.
func (c *Checker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	override, found, err := c.Store.GetOverride(ctx, principal.TenantID, WithVersion(art))
	if err != nil {
		return policy.Verdict{}, err
	}
	if !found {
		return policy.Verdict{Decision: policy.Allow}, nil
	}

	var reasons []string
	if override.Reason != "" {
		reasons = []string{override.Reason}
	}
	verdict := policy.Verdict{Decision: override.Decision, Reasons: reasons}
	if verdict.Decision != policy.Allow {
		verdict.Gates = []string{policy.GateGovernance}
		verdict.DecidedBy = override.SetBy
	}
	return verdict, nil
}
