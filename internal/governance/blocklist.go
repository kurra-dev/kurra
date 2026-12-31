// Package governance composes the gateway's package controls with the manual
// overrides and exceptions of internal/artifactgovernance: the blocklist (a
// manual block or allow over the automated checkers an edition adds), the
// reputation check and the minimum release age.
package governance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	artifactgovernancepg "github.com/kurra-dev/kurra/internal/artifactgovernance/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// NewBlocklist composes store's manual overrides with the automated checkers
// autos (nil entries are skipped): a manual override, in either direction,
// wins over every automated verdict; among the automated checkers the most
// severe decision wins, with reasons merged from every checker that produced
// that tier.
func NewBlocklist(store artifactgovernance.Store, autos ...cache.BlocklistChecker) cache.BlocklistChecker {
	return &compositeBlocklistChecker{manualStore: store, autos: autos}
}

// NewStore is the store every evaluation of an exception reads through: it
// marks the gates the organization's floors bar the exception from waiving. A
// missing resolver is a wiring error, not a reason to serve exceptions
// unguarded.
func NewStore(db *bun.DB, floors tenancy.FloorResolver) artifactgovernance.GuardedStore {
	if floors == nil {
		panic("governance: the store needs the organization floors")
	}
	return artifactgovernance.GuardedStore{Store: artifactgovernancepg.New(db), Floors: floors}
}

// CanonicalizeOverrides brings the overrides stored under a spelling no request
// is judged under to the one that is, and records each change. A block among
// them starts to refuse the package, so every one is logged.
func CanonicalizeOverrides(ctx context.Context, store artifactgovernance.Store, auditLogger *audit.Logger) error {
	c, ok := store.(artifactgovernance.OverrideCanonicalizer)
	if !ok {
		return errors.New("the governance store cannot canonicalize its overrides")
	}
	changes, err := c.CanonicalizeOverrides(ctx)
	if err != nil {
		return fmt.Errorf("canonicalize governance overrides: %w", err)
	}
	for _, c := range changes {
		msg := "a package override now applies: it was stored under a name no request matched"
		if c.Dropped {
			msg = "a package override was removed: another one names the same package"
		}
		slog.WarnContext(ctx, msg, "tenant", c.TenantID, "ecosystem", c.Was.Ecosystem, "decision", c.Was.Decision.String(),
			"name", c.Was.Name, "version", c.Was.Version, "canonical_name", c.Name, "canonical_version", c.Version)
		if auditLogger == nil {
			continue
		}
		if err := auditLogger.Record(ctx, c.AuditEvent()); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
	}
	return nil
}

// compositeBlocklistChecker composes artifactgovernance's manual
// override store with zero or more automated cache.BlocklistCheckers
// into one cache.BlocklistChecker:
// a manual override — set explicitly to policy.Allow or policy.Block —
// always wins, in either direction, over every
// automated layer. An explicit "allow" override must silence an
// automated block verdict just as much as an explicit
// "block" override must silence an automated allow — so
// this can't be built by composing artifactgovernance.Checker.Check's
// own collapsed policy.Verdict (Allow with no Reasons is
// indistinguishable there from "no override set" — see
// artifactgovernance.Checker.Check) with the autos; it has to go straight
// to Store.GetOverride's raw (Override, found bool, error).
//
// Among the autos themselves (once no manual override applies), the most
// severe Decision wins (policy.Block > policy.Warn > policy.Allow),
// with Reasons merged from every auto that produced that tier — an
// aggregation of cache.BlocklistChecker verdicts from N checkers. See
// checkAutos.
//
// Precedence across the automated checkers is block, then failure, then
// allow: a checker that cannot answer never hides a block another returned
// (see checkAutos). The same holds when the manual store cannot be read.
//
// Each entry in autos is nil-safe individually: a nil entry (an
// extension that is not wired) is skipped rather than
// called — see checkAutos. autos being empty entirely (no automated
// checker wired at all) falls through to a bare policy.Allow, same as
// before this type supported more than one.
type compositeBlocklistChecker struct {
	manualStore artifactgovernance.Store
	autos       []cache.BlocklistChecker
}

func (c *compositeBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	// npm, PyPI and RubyGems never set art.Version on the wire
	// (registry.Artifact.Version's own doc), so it is read from the file name
	// here: without it a version-scoped override (as opposed to a
	// whole-package one) could never match a real fetch and would be
	// silently inert.
	art = artifactgovernance.WithVersion(art)

	override, found, err := c.manualStore.GetOverride(ctx, principal.TenantID, art)
	if err != nil {
		// Whether a manual allow exists is unknown, so an automated block is
		// still the safe answer, even over an allow that could not be read; it
		// lasts as long as the verdict stays cached. Without one the store's
		// error stands and the gateway applies the tenant's posture.
		if v, aerr := c.checkAutos(ctx, principal, art, nil); aerr == nil && v.Decision == policy.Block {
			return v, nil
		}
		return policy.Verdict{}, err
	}
	return c.decide(ctx, principal, art, override, found)
}

// CheckVersions implements cache.BlocklistVersionsChecker: each version is
// judged as Check judges it, with the package's overrides read in one query
// when the store can, rather than once per version. Allowed versions are left
// out.
func (c *compositeBlocklistChecker) CheckVersions(ctx context.Context, principal auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	lister, ok := c.manualStore.(artifactgovernance.PackageOverrideLister)
	var overrides []artifactgovernance.Override
	if ok {
		var err error
		overrides, err = lister.PackageOverrides(ctx, principal.TenantID, art.Ecosystem, art.Name, art.Hosted)
		switch {
		case errors.Is(err, artifactgovernance.ErrNoPackageOverrides):
			ok = false
		case err != nil:
			return nil, err
		}
	}
	var out map[string]policy.Verdict
	for _, v := range versions {
		a := art
		a.Version, a.Path = v, ""
		var verdict policy.Verdict
		var err error
		if ok {
			override, found := artifactgovernance.ResolveOverride(overrides, a.Ecosystem, a.Name, v)
			verdict, err = c.decide(ctx, principal, a, override, found)
		} else {
			verdict, err = c.Check(ctx, principal, a)
		}
		if err != nil {
			return nil, err
		}
		if verdict.Decision != policy.Allow {
			if out == nil {
				out = make(map[string]policy.Verdict)
			}
			out[v] = verdict
		}
	}
	return out, nil
}

// HostedBlocks implements cache.BlocklistEcosystemChecker from the overrides of
// the ecosystem's hosted packages (hosted) or its mirrors' packages, read in
// one query. Only manual blocks are reported: the automated checkers allow
// every hosted artifact, since a public source says nothing true about one,
// and a mirror's listing is not judged by them.
// TestCompositeBlocklistChecker_HostedBlocksMatchesCheck holds the answers to
// Check's.
func (c *compositeBlocklistChecker) HostedBlocks(ctx context.Context, principal auth.Principal, ecosystem string, hosted bool) (cache.HostedBlocks, error) {
	lister, ok := c.manualStore.(artifactgovernance.EcosystemOverrideLister)
	if !ok {
		return nil, nil
	}
	overrides, err := lister.EcosystemOverrides(ctx, principal.TenantID, ecosystem, hosted)
	switch {
	case errors.Is(err, artifactgovernance.ErrNoPackageOverrides):
		return nil, nil
	case err != nil:
		return nil, err
	}
	h := &hostedBlocks{ecosystem: ecosystem, byName: map[string][]artifactgovernance.Override{}}
	lines := make([]string, 0, len(overrides))
	for _, o := range overrides {
		k := hostedBlocksKey(ecosystem, o.Name)
		h.byName[k] = append(h.byName[k], o)
		expires := ""
		if o.ExpiresAt != nil {
			expires = o.ExpiresAt.UTC().Format(time.RFC3339Nano)
		}
		lines = append(lines, strings.Join([]string{o.Name, o.Version, o.Decision.String(), o.Reason, o.Scope,
			o.SetAt.UTC().Format(time.RFC3339Nano), expires, strings.Join(o.Barred, ",")}, "\x00"))
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\x01")))
	h.fingerprint = hex.EncodeToString(sum[:8])
	return h, nil
}

// hostedBlocks is a cache.HostedBlocks over one ecosystem's overrides,
// grouped by the name a lookup folds to.
type hostedBlocks struct {
	ecosystem   string
	byName      map[string][]artifactgovernance.Override
	fingerprint string
}

// hostedBlocksKey folds a name the way an override of it may be spelled.
func hostedBlocksKey(ecosystem, name string) string {
	n, _ := artifactgovernance.CanonicalKey(ecosystem, name, "")
	return artifactgovernance.BlockKey(ecosystem, n)
}

func (h *hostedBlocks) Blocked(name, version string) (policy.Verdict, bool) {
	o, found := artifactgovernance.ResolveOverride(h.byName[hostedBlocksKey(h.ecosystem, name)], h.ecosystem, name, version)
	if !found || o.Decision != policy.Block {
		return policy.Verdict{}, false
	}
	var reasons []string
	if o.Reason != "" {
		reasons = []string{o.Reason}
	}
	return policy.Verdict{Decision: policy.Block, Reasons: reasons, Source: policy.SourceManual, Gates: []string{policy.GateGovernance}}, true
}

func (h *hostedBlocks) Fingerprint() string { return h.fingerprint }

// decide is Check's verdict once art's override is known.
func (c *compositeBlocklistChecker) decide(ctx context.Context, principal auth.Principal, art registry.Artifact, override artifactgovernance.Override, found bool) (policy.Verdict, error) {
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

// compositeGates are the refusal gates the composite itself evaluates.
var compositeGates = []string{policy.GateGovernance, policy.GateAdvisory, policy.GateAdvisoryUnavailable, policy.GateLicense}

// scopedException reports whether o is an allow that waives only some refusals
// rather than allowing outright: one limited to a gate, or one barred from a
// gate the composite evaluates, whose checks must still run.
func scopedException(o artifactgovernance.Override) bool {
	if o.Decision != policy.Allow {
		return false
	}
	if o.Scope != "" && o.Scope != artifactgovernance.ScopeAll {
		return true
	}
	return slices.ContainsFunc(o.Barred, func(g string) bool { return slices.Contains(compositeGates, g) })
}

// checkAutos evaluates every non-nil entry in c.autos and aggregates
// them into one verdict — most severe Decision wins, Reasons merged from
// only the checkers that produced that tier: a Decision strictly more
// severe than the running one replaces both Decision and Reasons; an
// equally severe one appends to Reasons; a less severe one is ignored
// entirely. policy.Decision's int ordering (Allow < Warn < Block)
// is what makes the plain ">"/"==" comparisons below correct.
//
// No autos at all (or every entry nil) reports policy.Allow with
// Source policy.SourceAllow — "nothing evaluated this at all," same as
// before this type supported more than one automated checker.
//
// Every checker is asked, even after one fails: a block outranks a failure,
// so a block any of them returns is the result, as a verdict with a nil
// error. Only when nothing blocks does a failure surface (the one error, or
// all of them joined), and the gateway then applies the tenant's posture. A
// failure is never waived by an exception: it cannot know what the failed
// checker would have said.
//
// exception, when set, waives each checker refusal it excepts; a result
// it turned to allow is reported as a manual decision.
func (c *compositeBlocklistChecker) checkAutos(ctx context.Context, principal auth.Principal, art registry.Artifact, exception *artifactgovernance.Override) (policy.Verdict, error) {
	result := policy.Verdict{Decision: policy.Allow}
	evaluated, waived := false, false
	var errs []error

	for _, auto := range c.autos {
		if auto == nil {
			continue
		}
		evaluated = true

		verdict, err := auto.Check(ctx, principal, art)
		if err != nil {
			errs = append(errs, err)
			continue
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
	if len(errs) > 0 {
		failure := errs[0]
		if len(errs) > 1 {
			failure = errors.Join(errs...)
		}
		if result.Decision != policy.Block {
			return policy.Verdict{}, failure
		}
		slog.WarnContext(ctx, "a blocklist checker failed, keeping the block another returned",
			"ecosystem", art.Ecosystem, "name", art.Name, "err", failure)
	}
	result.Source = policy.SourceAutomated
	if waived && result.Decision == policy.Allow {
		result.Source = policy.SourceManual
	}
	return result, nil
}

var (
	_ cache.BlocklistChecker          = (*compositeBlocklistChecker)(nil)
	_ cache.BlocklistVersionsChecker  = (*compositeBlocklistChecker)(nil)
	_ cache.BlocklistEcosystemChecker = (*compositeBlocklistChecker)(nil)
	_ blockindex.Rechecker            = (*compositeBlocklistChecker)(nil)
)

// freshChecker is an automated checker that can re-evaluate from current
// data instead of returning a stored verdict.
type freshChecker interface {
	Recheck(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error)
}

// Gates lists the indexed refusal gates Recheck evaluates.
func (c *compositeBlocklistChecker) Gates() []string {
	return slices.Clone(compositeGates)
}

// Recheck re-runs the gate that refused e's artifact and reports the status
// the entry should have: resolved when that gate no longer refuses it,
// excepted when an allow override covers the refusal, otherwise active.
func (c *compositeBlocklistChecker) Recheck(ctx context.Context, orgID string, e blockindex.Entry) (string, error) {
	principal := auth.Principal{TenantID: e.TenantID, OrganizationID: orgID}
	art := artifactgovernance.WithVersion(registry.Artifact{Ecosystem: e.Ecosystem, Name: e.Name, Version: e.Version, Path: e.Path})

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
