//go:build enterprise

package main

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/enterprise/minage"
	minagepg "github.com/kurra-dev/kurra/enterprise/minage/postgres"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// newMinAgeChecker wires the minimum release age policy (enterprise/minage).
// Always constructed, regardless of license: one process serves many
// organizations, and entitlement.FeatureMinimumAge is checked per
// organization inside the checker, so an unlicensed one is simply never
// gated — same shape as newTyposquatChecker. An ecosystem is covered when
// its adapter implements registry.ReleaseTimeAdapter.
//
// osvStore answers the security-fix bypass: a version OSV names as the fix for
// an advisory skips the age check when a tenant turns the bypass on. An
// unexpired governance exception covering min_age waives the policy.
func newMinAgeChecker(database *bun.DB, entitlementChecker entitlement.Checker, settings cache.SettingsResolver, osvStore osv.Store) cache.AgeChecker {
	c := minage.NewChecker(entitlementChecker, settings, minagepg.New(database))
	c.Fixes = &minage.OSVFixes{Store: osvStore}
	c.Exemptions = governanceExemptions{store: artifactgovernancepg.New(database)}
	return c
}

// governanceExemptions waives the minimum release age for an artifact an
// unexpired allow override covers.
type governanceExemptions struct {
	store artifactgovernance.Store
}

func (g governanceExemptions) Exempt(ctx context.Context, principal auth.Principal, art registry.Artifact) (minage.Exemption, error) {
	o, found, err := artifactgovernance.ExceptionFor(ctx, g.store, principal.TenantID, art, policy.GateMinAge)
	if err != nil || !found {
		return minage.Exemption{}, err
	}
	return minage.Exemption{Exempt: true, Reason: "exception: " + o.Reason}, nil
}
