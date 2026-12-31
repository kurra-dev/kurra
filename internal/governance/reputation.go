package governance

import (
	"context"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/typosquat"
)

// NewReputation is the typo-squatting/name-abuse check over the embedded
// popular names (see docs/squatting.md). An unexpired exception in store
// covering reputation lets a refused name through, and a tenant whose
// reputation action is warn is served such a name with a warning.
func NewReputation(store artifactgovernance.Store, settings cache.SettingsResolver) cache.ReputationChecker {
	if store == nil || settings == nil {
		panic("governance: the reputation check needs the governance store and the settings")
	}
	idx := typosquat.NewPopularityIndex(typosquat.LoadEmbeddedSeed())
	return &exceptedReputation{inner: typosquat.NewChecker(typosquat.NewDetector(idx)), store: store, settings: settings}
}

// exceptedReputation waives a reputation refusal an exception covers, turns
// one into a warning under the tenant's reputation action, and re-checks
// indexed reputation refusals.
type exceptedReputation struct {
	inner    cache.ReputationChecker
	store    artifactgovernance.Store
	settings cache.SettingsResolver
}

var (
	_ cache.ReputationChecker  = (*exceptedReputation)(nil)
	_ cache.ReputationCoverage = (*exceptedReputation)(nil)
	_ blockindex.Rechecker     = (*exceptedReputation)(nil)
)

// HasReputationData reports whether the wrapped checker has popular names for
// ecosystem. A checker that does not say is taken to have them.
func (e *exceptedReputation) HasReputationData(ecosystem string) bool {
	if c, ok := e.inner.(cache.ReputationCoverage); ok {
		return c.HasReputationData(ecosystem)
	}
	return true
}

// Check returns the detector's verdict, with a block waived by an exception
// or turned into a warning when the tenant only warns. An engine error is
// returned as it is, so the caller still fails secure.
func (e *exceptedReputation) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	v, err := e.inner.Check(ctx, principal, art)
	if err != nil || v.Decision != policy.Block {
		return v, err
	}
	o, found, err := artifactgovernance.ExceptionFor(ctx, e.store, principal.TenantID, art, policy.GateReputation)
	if err == nil && found {
		return policy.Verdict{Decision: policy.Allow, Reasons: []string{"exception: " + o.Reason}, Source: policy.SourceManual}, nil
	}
	if !e.blocks(ctx, principal.TenantID) {
		v.Decision = policy.Warn
	}
	return v, nil // a failed exception lookup leaves the verdict as it is
}

// blocks reports whether tenantID refuses a name the detector blocks. When
// the settings cannot be read the refusal stands.
func (e *exceptedReputation) blocks(ctx context.Context, tenantID string) bool {
	settings, err := e.settings.EffectiveSettings(ctx, tenantID)
	if err != nil {
		slog.WarnContext(ctx, "reputation: settings unavailable, refusing the name", "tenant_id", tenantID, "err", err)
		return true
	}
	return tenancy.ReputationBlocks(settings)
}

func (e *exceptedReputation) Gates() []string { return []string{policy.GateReputation} }

// Recheck reports resolved when the name no longer scores as a block or the
// tenant now only warns, excepted when an exception covers it, otherwise
// active.
func (e *exceptedReputation) Recheck(ctx context.Context, orgID string, entry blockindex.Entry) (string, error) {
	principal := auth.Principal{TenantID: entry.TenantID, OrganizationID: orgID}
	art := registry.Artifact{Ecosystem: entry.Ecosystem, Name: entry.Name, Version: entry.Version, Path: entry.Path}
	v, err := e.inner.Check(ctx, principal, art)
	if err != nil {
		return "", err
	}
	if v.Decision != policy.Block {
		return blockindex.StatusResolved, nil
	}
	_, found, err := artifactgovernance.ExceptionFor(ctx, e.store, entry.TenantID, art, policy.GateReputation)
	if err != nil {
		return "", err
	}
	if found {
		return blockindex.StatusExcepted, nil
	}
	settings, err := e.settings.EffectiveSettings(ctx, entry.TenantID)
	if err != nil {
		return "", err
	}
	if !tenancy.ReputationBlocks(settings) {
		return blockindex.StatusResolved, nil
	}
	return blockindex.StatusActive, nil
}
