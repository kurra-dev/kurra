//go:build enterprise

package main

import (
	"context"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/enterprise/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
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
// autos are the automated checkers to compose underneath the manual
// override — today, newAdvisoryQuarantineExtension's checker and
// newLicenseComplianceExtension's checker (either or both nil in an OSS
// build, or if the respective extension wasn't wired). The returned
// checker composes every one of them: a manual override, in either
// direction, always wins over any automated verdict; among the automated
// checkers themselves, the most severe decision wins, with reasons
// merged from every checker that produced that tier. See
// compositeBlocklistChecker.Check/checkAutos.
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
func newArtifactGovernanceChecker(database *bun.DB, entitlementChecker entitlement.Checker, autos ...cache.BlocklistChecker) (cache.BlocklistChecker, func(invalidate cache.BlocklistInvalidator) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := artifactgovernancepg.New(database)
	checker := &compositeBlocklistChecker{manualStore: store, autos: autos}
	buildExtendRoutes := func(invalidate cache.BlocklistInvalidator) func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		return func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
			artifactgovernance.RegisterAdminRoutes(admin, store, deps.Audit, invalidate, deps.BlockedArtifacts)
		}
	}
	return checker, buildExtendRoutes
}

// compositeBlocklistChecker composes artifactgovernance's manual
// override store with zero or more automated cache.BlocklistCheckers
// (today, enterprise/advisoryquarantine.Checker and
// enterprise/licensecompliance.Checker) into one cache.BlocklistChecker:
// a manual override — set explicitly to policy.Allow, policy.Quarantine,
// or policy.Block — always wins, in either direction, over every
// automated layer. An explicit "allow" override must silence an
// automated quarantine/block verdict just as much as an explicit
// "block"/"quarantine" override must silence an automated allow — so
// this can't be built by composing artifactgovernance.Checker.Check's
// own collapsed policy.Verdict (Allow with no Reasons is
// indistinguishable there from "no override set" — see
// artifactgovernance.Checker.Check) with the autos; it has to go straight
// to Store.GetOverride's raw (Override, found bool, error).
//
// Among the autos themselves (once no manual override applies), the most
// severe Decision wins (policy.Block > policy.Quarantine > policy.Allow),
// with Reasons merged from every auto that produced that tier — the same
// aggregation internal/policy.SeverityThreshold.Evaluate already applies
// across a scan.Report's findings, adapted by hand here from "findings in
// one report" to "verdicts from N checkers," since this composition
// point doesn't literally call that function (a different input shape:
// cache.BlocklistChecker verdicts, not scan.Finding severities). See
// checkAutos.
//
// Each entry in autos is nil-safe individually: a nil entry (an
// extension's OSS twin, or one simply not wired) is skipped rather than
// called — see checkAutos. autos being empty entirely (no automated
// checker wired at all) falls through to a bare policy.Allow, same as
// before this type supported more than one.
type compositeBlocklistChecker struct {
	manualStore artifactgovernance.Store
	autos       []cache.BlocklistChecker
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
	if found && !scopedException(override) {
		var reasons []string
		if override.Reason != "" {
			reasons = []string{override.Reason}
		}
		verdict := policy.Verdict{Decision: override.Decision, Reasons: reasons, Source: policy.SourceManual}
		if verdict.Decision != policy.Allow {
			verdict.Gates = []string{policy.GateGovernance}
		}
		return verdict, nil
	}
	if found {
		return c.checkAutos(ctx, principal, art, &override)
	}
	return c.checkAutos(ctx, principal, art, nil)
}

// scopedException reports whether o is an allow limited to one gate, which
// waives only that gate's refusals rather than allowing outright.
func scopedException(o artifactgovernance.Override) bool {
	return o.Decision == policy.Allow && o.Scope != "" && o.Scope != artifactgovernance.ScopeAll
}

// checkAutos evaluates every non-nil entry in c.autos and aggregates
// them into one verdict — most severe Decision wins, Reasons merged from
// only the checkers that produced that tier, exact mirror of
// policy.SeverityThreshold.Evaluate's own aggregation over scan.Report
// findings (internal/policy/policy.go): there, a Decision strictly more
// severe than the running one replaces both Decision and Reasons; an
// equally severe one appends to Reasons; a less severe one is ignored
// entirely. policy.Decision's int ordering (Allow < Quarantine < Block)
// is what makes the plain ">"/"==" comparisons below correct.
//
// No autos at all (or every entry nil) reports policy.Allow with
// Source policy.SourceAllow — "nothing evaluated this at all," same as
// before this type supported more than one automated checker. Any
// checker's own error aborts immediately and propagates as-is, same
// posture the single-auto version had.
//
// exception, when set, waives each checker refusal it excepts; a result
// it turned to allow is reported as a manual decision.
func (c *compositeBlocklistChecker) checkAutos(ctx context.Context, principal auth.Principal, art registry.Artifact, exception *artifactgovernance.Override) (policy.Verdict, error) {
	result := policy.Verdict{Decision: policy.Allow}
	evaluated, waived := false, false

	for _, auto := range c.autos {
		if auto == nil {
			continue
		}
		evaluated = true

		verdict, err := auto.Check(ctx, principal, art)
		if err != nil {
			return policy.Verdict{}, err
		}
		if exception != nil && exception.Excepts(verdict) {
			waived = true
			continue
		}

		switch {
		case verdict.Decision > result.Decision:
			result.Decision = verdict.Decision
			result.Reasons = append([]string(nil), verdict.Reasons...)
			result.Gates = append([]string(nil), verdict.Gates...)
			result.References = append([]string(nil), verdict.References...)
		case verdict.Decision == result.Decision:
			result.Reasons = append(result.Reasons, verdict.Reasons...)
			result.Gates = append(result.Gates, verdict.Gates...)
			result.References = append(result.References, verdict.References...)
		}
	}

	if !evaluated {
		return policy.Verdict{Decision: policy.Allow, Source: policy.SourceAllow}, nil
	}
	result.Source = policy.SourceAutomated
	if waived && result.Decision == policy.Allow {
		result.Source = policy.SourceManual
	}
	return result, nil
}

var (
	_ cache.BlocklistChecker = (*compositeBlocklistChecker)(nil)
	_ blockindex.Rechecker   = (*compositeBlocklistChecker)(nil)
)

// freshChecker is an automated checker that can re-evaluate from current
// data instead of returning a stored verdict.
type freshChecker interface {
	Recheck(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error)
}

// Gates lists the indexed refusal gates Recheck evaluates.
func (c *compositeBlocklistChecker) Gates() []string {
	return []string{policy.GateGovernance, policy.GateAdvisory, policy.GateAdvisoryUnavailable, policy.GateLicense}
}

// Recheck re-runs the gate that refused e's artifact and reports the status
// the entry should have: resolved when that gate no longer refuses it,
// excepted when an allow override covers the refusal, otherwise active.
func (c *compositeBlocklistChecker) Recheck(ctx context.Context, orgID string, e blockindex.Entry) (string, error) {
	principal := auth.Principal{TenantID: e.TenantID, OrganizationID: orgID}
	art := registry.Artifact{Ecosystem: e.Ecosystem, Name: e.Name, Version: e.Version, Path: e.Path}

	override, found, err := c.manualStore.GetOverride(ctx, e.TenantID, art)
	if err != nil {
		return "", err
	}

	refusal := policy.Verdict{Decision: policy.Allow}
	if e.Gate == policy.GateGovernance {
		if found && override.Decision != policy.Allow {
			refusal = policy.Verdict{Decision: override.Decision, Gates: []string{policy.GateGovernance}}
		}
	} else {
		for _, auto := range c.autos {
			if auto == nil {
				continue
			}
			var v policy.Verdict
			if fresh, ok := auto.(freshChecker); ok {
				v, err = fresh.Recheck(ctx, principal, art)
			} else {
				v, err = auto.Check(ctx, principal, art)
			}
			if err != nil {
				if e.Gate == policy.GateAdvisoryUnavailable {
					return "", nil // still unavailable: leave the entry as it is
				}
				return "", err
			}
			if v.Decision != policy.Allow && slices.Contains(v.Gates, e.Gate) {
				refusal = v
				break
			}
		}
	}

	switch {
	case refusal.Decision == policy.Allow:
		return blockindex.StatusResolved, nil
	case e.Gate != policy.GateGovernance && found && override.Decision == policy.Allow &&
		(!scopedException(override) || override.Excepts(refusal)):
		return blockindex.StatusExcepted, nil
	default:
		return blockindex.StatusActive, nil
	}
}
