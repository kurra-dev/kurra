// Package advisory is the shared, non-tenant-scoped cache in front of
// npm's advisories/bulk and audits/quick security-advisory endpoints
// (internal/api/npm.go's proxyNpmSecurity) — see internal/db/migrations'
// npm_advisory_cache migration for why this is deliberately NOT
// tenant-scoped, a considered exception to CLAUDE.md's "tenant-scope
// from the start" rule: a CVE against a public package@version is the
// same fact for every tenant that has it cached, so keying this per-
// tenant would just mean paying the same upstream lookup N times instead
// of once.
//
// The cache grain is (ecosystem, package, version) → advisories, not the
// whole request/response body — a full npm audit body is near-certain to
// be unique per project, so caching it opaquely would almost never hit.
// Resolver decomposes a client's request into per-package-version pairs,
// serves whatever's already cached and fresh, and only forwards the
// miss subset upstream (batched, via the caller-supplied BatchFetchFunc)
// — see Resolver's doc.
package advisory

import (
	"context"
	"encoding/json"
	"time"
)

// EcosystemNPM is the only ecosystem this package's two request/response
// shapers (bulk.go, quick.go) speak today — carried explicitly through
// Store's API (rather than hardcoded into the table) purely for symmetry
// if this ever generalizes to another ecosystem's own advisory API
// later; nothing here assumes it's ever anything but "npm".
const EcosystemNPM = "npm"

// Entry is one cached (ecosystem, name, version) row: the raw advisory
// array upstream returned for that exact package@version the last time
// it was checked, and when that check happened.
type Entry struct {
	// Advisories is the raw JSON array upstream's advisories/bulk
	// returned for this one package@version — e.g.
	// `[{"id":1234,"url":"...","severity":"high",...}, ...]`, or `[]`
	// for a package@version confirmed to have none (still worth caching:
	// most audited packages are clean, and a cached "no advisories"
	// answer is what makes repeat audits of an already-clean dependency
	// tree free).
	Advisories json.RawMessage
	// CheckedAt is when this row was last verified against upstream —
	// compared against Resolver's TTL to decide whether it's still
	// fresh enough to serve without a fresh upstream call.
	CheckedAt time.Time
}

// Store is the cache's persistence boundary — see the postgres
// subpackage for the implementation against npm_advisory_cache.
type Store interface {
	// Get looks up one exact (ecosystem, name, version) row. ok is false
	// when nothing is cached yet for this triple — a plain miss, not an
	// error.
	Get(ctx context.Context, ecosystem, name, version string) (Entry, bool, error)
	// Set upserts one row, overwriting whatever was cached before —
	// Resolver calls this after every fresh upstream check, including
	// ones that came back with zero advisories (see Entry.Advisories'
	// doc on why an empty result is still worth writing).
	Set(ctx context.Context, ecosystem, name, version string, advisories json.RawMessage, checkedAt time.Time) error
}

// NameVersion is one (package name, version) pair — Resolver's whole
// vocabulary. Version is either an exact resolved semver (the only kind
// Store ever keys on — see IsExactVersion) or, when used in Resolver.
// Resolve's passthrough slice, a raw range/specifier string that's never
// cache-keyed at all.
type NameVersion struct {
	Name    string
	Version string
}
