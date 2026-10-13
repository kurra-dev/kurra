//go:build enterprise

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/enterprise/licensecompliance"
	licensecompliancepg "github.com/kurra-dev/kurra/enterprise/licensecompliance/postgres"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

// newLicenseComplianceExtension wires up per-tenant SPDX license allow/
// deny enforcement — Phase A (npm) plus Phase B's pypi/cargo/maven/
// nuget/go — see the OSS-tagged twin of this file and
// enterprise/licensecompliance's package doc. Always wired in here, like
// newArtifactGovernanceChecker/newAdvisoryBlockExtension — the
// license gate lives inside licensecompliance.Checker.Check itself.
//
// npm keeps its own direct, first-party fetcher (newNpmLicenseFetcher,
// unchanged from Phase A) — the other five ecosystems share one
// deps.dev-backed depsDevLicenseFetcher, one instance per ecosystem, each
// closed over its own deps.dev "system" name (see
// licensecompliance.Checker.Fetchers' doc for why: npm's registry
// already returns an authoritative license field on the same fetch kurra
// needs anyway, while a native per-ecosystem fetch for the other five is
// either substantially more complex or, for Go modules, doesn't exist at
// all).
//
// cacheTTL is licensecompliance.Checker.CacheTTL's constructor-style
// argument (see that field's doc) — <= 0 defers to the package's own
// default. Unlike advisoryblock's SyncCheckTimeout, this isn't
// exposed as its own Config/env knob yet: a resolved package-version
// license changes essentially never, so there's no operational reason to
// tune this per deployment today. Callers that want a different value
// pass one directly.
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
		Fetchers: map[string]licensecompliance.LicenseFetcher{
			"npm":   newNpmLicenseFetcher(gateway, adapter),
			"pypi":  newDepsDevLicenseFetcher(depsDevSystemPyPI, 0),
			"cargo": newDepsDevLicenseFetcher(depsDevSystemCargo, 0),
			"maven": newDepsDevLicenseFetcher(depsDevSystemMaven, 0),
			"nuget": newDepsDevLicenseFetcher(depsDevSystemNuGet, 0),
			"go":    newDepsDevLicenseFetcher(depsDevSystemGo, 0),
			// A gemspec's licenses are free text ("Apache 2.0", "BSD"), which
			// deps.dev normalizes to SPDX; Packagist requires SPDX identifiers
			// itself, so Composer is read from the registry.
			"rubygems": newDepsDevLicenseFetcher(depsDevSystemRubyGems, 0),
			"composer": newPackagistLicenseFetcher(0),
		},
		CacheTTL: cacheTTL,
		// An Alpine or RPM package states its license only in the file; what the
		// mirror read is kept, so a cached file is still judged by it.
		Observed: store,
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
	if err := f.gateway.WaitUpstream(ctx, auth.Principal{}, art, f.adapter); err != nil {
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

// depsDevBaseURL is deps.dev's public v3 API — see
// https://docs.deps.dev/api/v3/. depsDevLicenseFetcher is the only
// caller in this codebase; nothing else in kurra talks to deps.dev today.
const depsDevBaseURL = "https://api.deps.dev/v3"

// depsDevSystem is one of deps.dev's own package-system identifiers, as
// used in its URL path — see
// https://docs.deps.dev/api/v3/#getpackage. Exactly one
// depsDevLicenseFetcher is constructed per value kurra enforces, each
// baked in at construction (see newDepsDevLicenseFetcher) — the
// LicenseFetcher interface itself carries no ecosystem parameter (see
// licensecompliance.LicenseFetcher's own doc for why not), so the mapping
// from kurra ecosystem name to deps.dev system lives entirely in which
// depsDevLicenseFetcher instance newLicenseComplianceExtension wires into
// which licensecompliance.Checker.Fetchers slot.
type depsDevSystem string

const (
	depsDevSystemPyPI  depsDevSystem = "PYPI"
	depsDevSystemCargo depsDevSystem = "CARGO"
	depsDevSystemMaven depsDevSystem = "MAVEN"
	depsDevSystemNuGet depsDevSystem = "NUGET"
	depsDevSystemGo    depsDevSystem = "GO"

	depsDevSystemRubyGems depsDevSystem = "RUBYGEMS"
)

// defaultDepsDevTimeout bounds a single deps.dev request/response — a
// real external network call to a service kurra doesn't control the
// availability of, so this needs a real finite bound (unlike, say, a
// call to kurra's own Postgres). 5s is generous for a single small JSON
// document but still finite enough that a hung deps.dev doesn't wedge a
// Checker.Check call indefinitely.
const defaultDepsDevTimeout = 5 * time.Second

// depsDevLicenseFetcher implements licensecompliance.LicenseFetcher
// against deps.dev's public API (https://docs.deps.dev/api/v3/) — the
// unified fetcher backing pypi/cargo/maven/nuget/go license resolution
// (see newLicenseComplianceExtension's doc for why these five share this
// one implementation rather than each getting an npmLicenseFetcher-style
// direct fetch). One instance per deps.dev system — system is fixed at
// construction, never passed per-call, since LicenseFetcher.FetchLicense
// only takes (name, version).
type depsDevLicenseFetcher struct {
	system  depsDevSystem
	client  *http.Client
	baseURL string // depsDevBaseURL in production; overridden by tests against an httptest.Server.
}

// newDepsDevLicenseFetcher builds a depsDevLicenseFetcher for system.
// timeout <= 0 uses defaultDepsDevTimeout — same "constructor-arg with a
// package-level default" convention as
// enterprise/osvingest/client.go's newHTTPClient.
func newDepsDevLicenseFetcher(system depsDevSystem, timeout time.Duration) *depsDevLicenseFetcher {
	if timeout <= 0 {
		timeout = defaultDepsDevTimeout
	}
	return &depsDevLicenseFetcher{
		system:  system,
		client:  &http.Client{Timeout: timeout},
		baseURL: depsDevBaseURL,
	}
}

// depsDevVersionResponse is the subset of deps.dev's GetVersion response
// (https://docs.deps.dev/api/v3/#getversion) this fetcher cares about.
// licenses is already SPDX-normalized per deps.dev's own contract, with
// one documented exception: an unparseable/non-SPDX license situation
// (e.g. a PyPI package with a free-text or missing license) comes back
// as the literal string "non-standard" — see FetchLicense.
type depsDevVersionResponse struct {
	Licenses []string `json:"licenses"`
}

// depsDevNonStandardLicense is deps.dev's own sentinel for "this
// version's license couldn't be resolved to a real SPDX identifier" —
// confirmed live against a real PyPI response. FetchLicense treats it
// exactly like npmLicenseFetcher's own "no license found" case: found is
// false, not a literal SPDX identifier to hand to spdxexp.
const depsDevNonStandardLicense = "non-standard"

// FetchLicense implements licensecompliance.LicenseFetcher.
//
// A non-200 response (package/version not found upstream, or a deps.dev
// outage) resolves to found=false, err=nil — nothing to evaluate against,
// not a hard error, same "a non-200 means nothing to evaluate, not a
// crash" posture as npmLicenseFetcher.FetchLicense. A genuine network/
// timeout error propagates as err, same as npm's fetcher.
//
// Multiple licenses (a dual-licensed package) are joined with " OR " into
// one SPDX expression string — the same normalization convention
// parseNPMLicense already applies to npm's legacy `licenses` array,
// applied consistently here too.
func (f *depsDevLicenseFetcher) FetchLicense(ctx context.Context, name, version string) (string, bool, error) {
	reqURL := fmt.Sprintf("%s/systems/%s/packages/%s/versions/%s",
		f.baseURL, f.system, url.PathEscape(name), url.PathEscape(version))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", false, fmt.Errorf("licensecompliance: build deps.dev request: %w", err)
	}

	res, err := f.client.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("licensecompliance: deps.dev fetch: %w", err)
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return "", false, nil
	}

	var doc depsDevVersionResponse
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return "", false, fmt.Errorf("licensecompliance: decode deps.dev response: %w", err)
	}

	var licenses []string
	for _, l := range doc.Licenses {
		if l == "" || l == depsDevNonStandardLicense {
			continue
		}
		licenses = append(licenses, l)
	}
	if len(licenses) == 0 {
		return "", false, nil
	}

	return strings.Join(licenses, " OR "), true, nil
}

var _ licensecompliance.LicenseFetcher = (*depsDevLicenseFetcher)(nil)
