//go:build enterprise

package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// newArtifactGovernanceChecker wires up manual artifact block/quarantine
// overrides — see the OSS-tagged twin of this file and
// cache.BlocklistChecker's doc. Like newUpstreamAccessChecker, always
// wired in here — the license gate lives inside
// artifactgovernance.Checker.Check itself.
//
// auto is the automated advisory-quarantine checker from
// newAdvisoryQuarantineExtension (nil in an OSS build, or if that
// extension wasn't wired) — the returned checker composes the two: a
// manual override, in either direction, always wins over an automated
// verdict. See compositeBlocklistChecker.Check.
//
// The second return value is two-phase rather than a plain ExtendRoutes
// closure: the caller wraps the returned checker in
// cache.NewCachedBlocklistChecker (see the 2026-09-22 performance audit
// Finding 1) *after* this function returns, and that cache is exactly
// what needs to be passed back in here as the admin routes' invalidator
// — SetOverride/ClearOverride must evict the affected cache entry so a
// manual block/unblock takes effect on the very next fetch instead of
// waiting out the cache's TTL. Passing the invalidator as a second call
// rather than a constructor parameter avoids a construction-order cycle
// (the cache can't be built before this checker exists to wrap).
func newArtifactGovernanceChecker(database *bun.DB, entitlementChecker entitlement.Checker, auto cache.BlocklistChecker) (cache.BlocklistChecker, func(invalidate cache.BlocklistInvalidator) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := artifactgovernancepg.New(database)
	checker := &compositeBlocklistChecker{manualStore: store, auto: auto}
	buildExtendRoutes := func(invalidate cache.BlocklistInvalidator) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
			artifactgovernance.RegisterAdminRoutes(admin, store, deps.Audit, invalidate)
		}
	}
	return checker, buildExtendRoutes
}

// compositeBlocklistChecker composes artifactgovernance's manual
// override store with an automated cache.BlocklistChecker (today, only
// enterprise/advisoryquarantine.Checker) into one cache.BlocklistChecker:
// a manual override — set explicitly to policy.Allow, policy.Quarantine,
// or policy.Block — always wins, in either direction. An explicit
// "allow" override must silence an automated quarantine/block verdict
// just as much as an explicit "block"/"quarantine" override must silence
// an automated allow — so this can't be built by composing
// artifactgovernance.Checker.Check's own collapsed policy.Verdict (Allow
// with no Reasons is indistinguishable there from "no override set" —
// see artifactgovernance.Checker.Check) with auto.Check; it has to go
// straight to Store.GetOverride's raw (Override, found bool, error).
//
// auto is nil-safe: nil in an OSS build (newAdvisoryQuarantineExtension's
// OSS twin), or if that extension simply wasn't wired — falls through to
// a bare policy.Allow instead of calling it.
type compositeBlocklistChecker struct {
	manualStore artifactgovernance.Store
	auto        cache.BlocklistChecker
}

func (c *compositeBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	// npm never sets art.Version on the wire (registry.Artifact.Version's
	// own doc) — recovering it from Path here is required before
	// GetOverride's exact-version match has anything real to compare
	// against; without this, a version-scoped override (as opposed to a
	// whole-package one) could never match a real fetch and would be
	// silently inert. Mirrors what
	// enterprise/advisoryquarantine.Checker.Check already does for the
	// automated side of this same composition.
	if art.Ecosystem == advisory.EcosystemNPM {
		if v, ok := advisory.VersionFromNPMTarballPath(art.Name, art.Path); ok {
			art.Version = v
		}
	}

	override, found, err := c.manualStore.GetOverride(ctx, principal.TenantID, art)
	if err != nil {
		return policy.Verdict{}, err
	}
	if found {
		var reasons []string
		if override.Reason != "" {
			reasons = []string{override.Reason}
		}
		return policy.Verdict{Decision: override.Decision, Reasons: reasons, Source: policy.SourceManual}, nil
	}

	if c.auto == nil {
		return policy.Verdict{Decision: policy.Allow, Source: policy.SourceAllow}, nil
	}
	verdict, err := c.auto.Check(ctx, principal, art)
	if err != nil {
		return policy.Verdict{}, err
	}
	verdict.Source = policy.SourceAutomated
	return verdict, nil
}

var _ cache.BlocklistChecker = (*compositeBlocklistChecker)(nil)
