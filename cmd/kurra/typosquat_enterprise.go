//go:build enterprise

package main

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/enterprise/typosquat"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// newTyposquatChecker wires up fast-path typo-squatting/name-abuse
// detection (enterprise/typosquat) — see the OSS-tagged twin of this
// file and the typosquatting design.
//
// Always constructed here, regardless of license — like
// newUpstreamAccessChecker, not like
// newCustomRolesExtension's route-registration gate. One kurra process
// serves many organizations, and licensing is decided per-organization
// (Principal.OrganizationID), not per-process: entitlement.FeatureTyposquatDetection
// is checked inside enterprise/typosquat.Checker.Check on every request,
// so an unlicensed organization simply always gets policy.Allow back
// from it, same effective behavior as this being nil in the OSS build.
//
// An unexpired governance exception covering reputation lets a refused name
// through.
func newTyposquatChecker(database *bun.DB, entitlementChecker entitlement.Checker) cache.ReputationChecker {
	idx := typosquat.NewPopularityIndex(typosquat.LoadEmbeddedSeed())
	return &exceptedReputation{
		inner: typosquat.NewChecker(typosquat.NewDetector(idx), entitlementChecker),
		store: artifactgovernancepg.New(database),
	}
}

// exceptedReputation waives a reputation refusal an exception covers, and
// re-checks indexed reputation refusals.
type exceptedReputation struct {
	inner cache.ReputationChecker
	store artifactgovernance.Store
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

func (e *exceptedReputation) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	v, err := e.inner.Check(ctx, principal, art)
	if err != nil || v.Decision != policy.Block {
		return v, err
	}
	o, found, err := artifactgovernance.ExceptionFor(ctx, e.store, principal.TenantID, art, policy.GateReputation)
	if err != nil || !found {
		return v, nil // the refusal stands when the exception lookup fails
	}
	return policy.Verdict{Decision: policy.Allow, Reasons: []string{"exception: " + o.Reason}, Source: policy.SourceManual}, nil
}

func (e *exceptedReputation) Gates() []string { return []string{policy.GateReputation} }

// Recheck reports resolved when the name no longer scores as a block,
// excepted when an exception covers it, otherwise active.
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
	return blockindex.StatusActive, nil
}
