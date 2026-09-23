//go:build enterprise

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/licensecompliance"
	licensecompliancepg "github.com/kurra-dev/kurra/enterprise/licensecompliance/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

// newLicenseComplianceExtension wires up per-tenant SPDX license allow/
// deny enforcement (Phase A: npm only) — see the OSS-tagged twin of this
// file and enterprise/licensecompliance's package doc. Always wired in
// here, like newArtifactGovernanceChecker/newAdvisoryQuarantineExtension
// — the license gate lives inside licensecompliance.Checker.Check
// itself.
//
// cacheTTL is licensecompliance.Checker.CacheTTL's constructor-style
// argument (see that field's doc) — <= 0 defers to the package's own
// default. Unlike advisoryQuarantine's SyncCheckTimeout, this isn't
// exposed as its own Config/env knob yet in Phase A: a resolved
// package-version license changes essentially never, so there's no
// operational reason to tune this per deployment today. Callers that
// want a different value pass one directly.
func newLicenseComplianceExtension(
	database *bun.DB,
	entitlementChecker entitlement.Checker,
	gateway *cache.Gateway,
	adapter *npm.Adapter,
	cacheTTL time.Duration,
) (cache.BlocklistChecker, func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps)) {
	store := licensecompliancepg.New(database)
	checker := &licensecompliance.Checker{
		Store:       store,
		Entitlement: entitlementChecker,
		Fetcher:     newNpmLicenseFetcher(gateway, adapter),
		CacheTTL:    cacheTTL,
	}

	extendRoutes := func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps) {
		licensecompliance.RegisterAdminRoutes(admin, store, deps.Audit)
	}

	return checker, extendRoutes
}

// npmLicenseFetcher implements licensecompliance.LicenseFetcher against
// a real npm upstream via registry/npm.Adapter.FetchVersionManifest —
// mirrors cmd/kurra/advisory.go's newNpmAdvisoryFetchBatch construction
// pattern: rate-limited against the same per-upstream budget every other
// npm fetch shares (gateway.WaitUpstream), and deliberately
// unauthenticated (cred: nil) for the same reason
// newNpmAdvisoryFetchBatch's own doc gives — this fetch's result feeds a
// cache any tenant's request can populate/read (see
// licensecompliance.Checker.resolveLicense), so there's no single
// tenant's outbound credential that's correct to spend on it.
type npmLicenseFetcher struct {
	gateway *cache.Gateway
	adapter *npm.Adapter
}

func newNpmLicenseFetcher(gateway *cache.Gateway, adapter *npm.Adapter) *npmLicenseFetcher {
	return &npmLicenseFetcher{gateway: gateway, adapter: adapter}
}

// FetchLicense implements licensecompliance.LicenseFetcher.
func (f *npmLicenseFetcher) FetchLicense(ctx context.Context, name, version string) (string, bool, error) {
	art := registry.Artifact{Ecosystem: "npm", Name: name}
	if err := f.gateway.WaitUpstream(ctx, art, f.adapter); err != nil {
		return "", false, fmt.Errorf("licensecompliance: rate limit wait: %w", err)
	}

	res, err := f.adapter.FetchVersionManifest(ctx, nil, name, version)
	if err != nil {
		return "", false, fmt.Errorf("licensecompliance: upstream fetch: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		// A 404 (version doesn't exist upstream, or was unpublished) or
		// any other non-200 — nothing to evaluate against, not a hard
		// error, same "kurra has no opinion on non-200s" posture as
		// registry/npm.Adapter.FetchMetadata/FetchSecurityJSON.
		return "", false, nil
	}

	license, found := parseNPMLicense(res.Body)
	return license, found, nil
}

var _ licensecompliance.LicenseFetcher = (*npmLicenseFetcher)(nil)

// npmLegacyLicense is one entry of npm's legacy pre-SPDX `licenses`
// array shape — e.g. {"type":"MIT","url":"..."}. See parseNPMLicense.
type npmLegacyLicense struct {
	Type string `json:"type"`
}

// parseNPMLicense extracts a single normalized SPDX-ish expression
// string out of a real npm version-manifest document (the response body
// registry/npm.Adapter.FetchVersionManifest returns), handling every
// shape npm's own wire format has actually used over the registry's
// history:
//
//   - the modern shape: a bare "license" string field, e.g.
//     "license":"MIT" or "license":"MIT AND Apache-2.0" — passed through
//     as-is; spdxexp.ValidateLicenses/Satisfies (licensecompliance.
//     Checker.Check) are what actually validate/evaluate it, not this
//     function.
//   - an older, pre-SPDX object shape some packages still carry:
//     "license":{"type":"MIT","url":"..."} — Type is used.
//   - npm's legacy (pre-"license" field) shape: a "licenses" array,
//     e.g. "licenses":[{"type":"MIT","url":"..."}, ...] — every entry's
//     Type is joined with " OR ". npm's own historical convention
//     treated multiple `licenses` entries as alternatives the consumer
//     could pick from, not a conjunction (unlike a modern "MIT AND
//     Apache-2.0" expression, which means both apply); this
//     normalization assumes that reading is correct. Confirmed against a
//     real npm packument carrying this legacy shape was not possible in
//     this environment (no live network egress to registry.npmjs.org
//     from this session for an ad-hoc search) — this is a documented
//     assumption, not a live-verified one, and worth a follow-up spot
//     check against a real old package if one turns up.
//
// found is false when the document has neither field at all, or neither
// resolves to a non-empty string — Checker.Check treats that as "unknown
// license," not an error.
func parseNPMLicense(body []byte) (license string, found bool) {
	var doc struct {
		License  json.RawMessage    `json:"license"`
		Licenses []npmLegacyLicense `json:"licenses"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", false
	}

	if len(doc.License) > 0 {
		var s string
		if err := json.Unmarshal(doc.License, &s); err == nil && s != "" {
			return s, true
		}
		var obj npmLegacyLicense
		if err := json.Unmarshal(doc.License, &obj); err == nil && obj.Type != "" {
			return obj.Type, true
		}
	}

	if len(doc.Licenses) > 0 {
		var types []string
		for _, l := range doc.Licenses {
			if l.Type != "" {
				types = append(types, l.Type)
			}
		}
		if len(types) > 0 {
			return strings.Join(types, " OR "), true
		}
	}

	return "", false
}
