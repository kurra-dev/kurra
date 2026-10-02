# npm

npm is served per registry. A tenant has any number of npm registries, each
with a slug, and every npm URL is `/npm/<slug>/...`: point the client at
`registry=https://<kurra>/npm/<slug>/` (or `@scope:registry=` for one
scope). A registry is either a **mirror**, a pull-through cache in front of
`registry.npmjs.org` (or a tenant's own configured private registry), or
**hosted**, where the tenant publishes its own packages and kurra is the
origin. Every tenant starts with a mirror whose slug is `npmjs`. An unknown
or removed slug is a 404 in npm's `{"error": "..."}` shape, and the slug
is only looked up among the calling token's own tenant's registries.
Hosted publishing is part of the open-source build; writes (publish,
deprecate, dist-tag) need a license that includes hosted registries,
while reads and unpublish keep working if it lapses.

A hosted registry only ever serves what was published to it: a miss is a
404 and never a fetch from `registry.npmjs.org`, so a dependency-confusion
attempt cannot be answered by the public registry. Publishing to a mirror is
refused (405). The same package name in two hosted registries (even of one
tenant) is two independent packages. `api.NpmHosted` is an interface only
because `internal/npmhosted` imports `internal/api`.

`internal/registry/npm` fetches tarballs and (as a
`registry.MetadataAdapter`) metadata from whichever upstream applies;
`internal/api/npm.go` owns routing (`/npm/:slug/*pkg` behind the npm auth
middleware and `api.ResolveRegistry`) and the mirror protocol: live-proxying
and rewriting the mirror's metadata document. `internal/npmhosted` owns
everything hosted-registry-specific: packument/tarball requests for the
registry's own packages, and handling `npm publish`/`deprecate`/`unpublish`/
`dist-tag`.

A package's mirror metadata document (`GET /npm/{slug}/{pkg}`) is mutable
(npm can publish a new version to it at any time), so it's fetched from
upstream fresh on every request (conditionally, via `ETag`), with each
version's `dist.tarball` URL rewritten to point back at kurra
(`<base URL>/npm/<slug>/...`) instead of the real registry (otherwise a
client would fetch the tarball directly and bypass the cache entirely). The
base URL is the configured `KURRA_BASE_URL`, never the request's `Host`
header. A mirrored tarball itself (`GET /npm/{slug}/{pkg}/-/{file}`) is
immutable once published, so it's cached: `internal/cache.Gateway` checks
storage first, fetches from upstream through `registry/npm.Adapter` on a
miss, then serves from storage from then on. A hosted registry's packument
and tarball are built straight from `internal/npmpackage`/`storage.Store`
instead: there's no upstream to fetch from or cache against. For now every
mirror registry of a tenant uses the same upstream and shares one cache.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

### Mirror (registry.npmjs.org, or a tenant's private upstream)

- Metadata live-proxy with tarball-URL rewriting, via
  `cache.Gateway.FetchMetadataLive` (`registry.MetadataAdapter`): rate-limited
  against the same per-upstream budget as the tarball path
  (`cache.upstreamLimiter`), with a tenant's configured outbound credential
  attached the same way `fetchUpstream` attaches one for tarballs.
  Concurrent identical metadata
  requests are coalesced (`singleflightDoValue`, not `cache.Gateway`'s
  storage-miss `inflight` group: the whole response is read into memory
  here, so there's no streaming-to-disk hazard to avoid). Conditional
  requests (`ETag`/`If-None-Match`) against a small in-process, size-bounded
  LRU (`cache.metadataCache`) mean an unchanged document is served from a
  cached 304 instead of paying for a full fetch + body read + JSON rewrite
  every time. See `FetchMetadataLive`'s doc comment for why this cache is
  deliberately in-memory-only (a miss just costs one extra fetch, never
  staleness, since every request still revalidates live with upstream).
- Cache-through tarball fetch, with the same single-flight coalescing,
  fetch-mode choice (cache-first/direct), and outbound-credential support.
- **A tenant can configure their own private npm upstream**
  (`npm_upstream_url`, a `tenancy.EffectiveSettings` key: the same "New
  settings key" pattern `cache.ResolveFetchMode` and every other
  per-tenant knob in this codebase use), read by `resolveNpmAdapter`
  (`internal/api/npm.go`). Unset (the default) means every tenant mirrors
  `registry.npmjs.org`, unchanged from before this existed. For now
  **one upstream per tenant**, resolved from the authenticated principal
  and shared by every mirror registry of the tenant, and path-addressed
  (`/npm/<slug>/`) rather than hostname-routed the way OCI/Helm
  mirrors are: npm clients have no per-request hostname-addressing
  constraint (a `docker pull myregistry.com/image` bakes the registry
  host into the pull itself; an npm client just has one `registry=` URL
  in `.npmrc`), so hostname routing would be solving a problem npm's
  protocol doesn't actually have. A configured upstream gets its own
  `*npm.Adapter` built per request (`registry/oci.Adapter`'s same
  per-request-construction reason; see `cache.Gateway.FetchWithAdapter`'s
  doc comment) and its own rate-limit bucket (`npm.Adapter.UpstreamHost`,
  mirroring OCI's `upstreamHoster`). The outbound credential
  (`internal/credential`) stays keyed the same way regardless: a tenant
  has exactly one upstream at a time, so there's no ambiguity to
  disambiguate the way OCI's per-upstream-row credential scoping exists
  for.
- Bearer-token inbound auth, verified live against a real `npm install`.
- `npm audit`'s security-advisory protocol: `POST
  -/npm/v1/security/advisories/bulk` and `POST
  -/npm/v1/security/audits/quick`. Backed by a shared, **non-tenant-
  scoped** advisory cache (`internal/advisory`, `Deps.Advisory`) whenever
  a tenant is on the shared default npm upstream: each request is
  decomposed into per-`(package, version)` lookups rather than cached as
  one opaque body (every project's dependency tree is different, so a
  whole-body cache would almost never hit). A CVE against
  `lodash@4.17.4` is the same fact for every tenant and every audit call,
  so it's checked against upstream once and reused, not re-fetched per
  request. Cache-miss pairs are batched into `advisories/bulk` upstream
  calls, rate-limited against the same per-upstream budget
  (`Gateway.WaitUpstream`) every other npm fetch shares; verified live
  that these calls are unauthenticated (registry.npmjs.org's
  advisories/bulk answers anonymously), and since a fetch's result is
  written into the shared cache for every tenant to read (not just
  whichever tenant's request triggered the miss), no single tenant's
  outbound credential is spent on it. A row is served without a fresh
  upstream check for up to `KURRA_ADVISORY_CACHE_TTL` (default 6h) after
  its last check.
  **A tenant with their own `npm_upstream_url` configured always bypasses
  this cache entirely**. Live-proxied straight to their own upstream,
  uncached, exactly as before this cache existed: a private upstream's
  advisory data isn't safe to fold into data shared across every tenant.
  A version string npm submits that isn't a single resolved semver (a
  real range/specifier) is never cache-keyed either: always forwarded
  upstream, live, every call. See `internal/advisory`'s package doc.
  Verified live against a real npm 11 client (`npm install` + `npm
  audit` through a logging proxy in front of registry.npmjs.org): a
  modern client only ever calls `advisories/bulk`, with exact resolved
  install versions in every entry (`@npmcli/arborist`'s own
  `prepareBulkData` collects `node.version`, never a range).
  `audits/quick` is npm's own client-side fallback for when `bulk` isn't
  reachable/supported, still served here for compatibility with older
  clients, but not what a current `npm audit` run actually exercises.

### Publish (hosted registries)

- `npm publish`, `npm unpublish` (one version or the whole package),
  `npm deprecate`, and `npm dist-tag add/rm/ls`: all backed by
  `internal/npmpackage` (package and version tables that belong to a hosted
  registry, unique per registry and name, and per registry, name and
  canonical version, so `1.0.0` and `v1.0.0` cannot both exist). Tarballs are
  stored under the registry's own prefix in the tenant's bucket
  (`<registry-id>/npm/<name>/<file>`), so removing a registry's content is
  one prefix delete. Each package carries a `rev` that every write bumps in
  the same transaction. A tarball's `dist` object
  (`shasum`/`integrity`) is always computed server-side from the bytes
  actually stored, never trusted from the publish payload's own claims,
  same "verify, don't trust" posture as OCI manifest push's
  referenced-blob check.
- Gated by the `npm:publish` permission on the PUT/DELETE routes (checked
  when the registry is resolved): npm's read path stays gated purely by
  token validity like every other ecosystem, but writing a registry's
  packages is a write action like OCI push, not a read. `npm audit`'s POST
  needs only a valid token. Publish, deprecate and dist-tag
  add/rm additionally need the hosted-registry license
  (`entitlement.FeatureHostedRegistry`); without it they answer 403
  `{"error": ..., "code": "quota_exceeded"}`. Reads, tarball downloads
  and unpublish are never license-gated, so a lapsed organization keeps
  serving and can still remove what it published.
- `internal/npmhosted`'s own test suite covers publish/duplicate/
  read-only/tenant-isolation/dist-tags/deprecate/unpublish/lapsed-license against real
  HTTP requests through `api.NewRouter`. npm's undocumented unpublish
  wire protocol (below) was originally reverse-engineered against a real
  `npm` CLI.

### SLSA/in-toto build provenance: enterprise-only

`npm publish --provenance` (GitHub/GitLab trusted publishing) sends the
signed attestation bundle inline, as a second `_attachments` entry
alongside the tarball: no separate upload step, no extra CI tooling
beyond what a tenant's pipeline already runs. `HandlePublish` recognizes
it by its `<name>-<version>.sigstore` filename suffix and verifies it
with `enterprise/provenance.Ingester` after the tarball is durably
stored:

- The bundle's own DSSE subject digest is checked against the tarball's
  own **sha512**: npm's real provenance bundle carries a sha512 subject
  (matching npm's own `integrity` convention), not sha256, and the
  verifier is keyed to that per-ecosystem, not one hardcoded algorithm.
- Verification is a real Sigstore Bundle check
  (`github.com/sigstore/sigstore-go`) against an embedded, offline
  Sigstore public-good trust root by default (an org can configure its
  own via the existing `PUT .../organizations/{org_id}/settings`
  endpoint): DSSE signature, Fulcio certificate chain, and Rekor
  transparency-log inclusion, not just "a signature exists somewhere."
  Builder identity (source repository, ref, workflow, run URL) comes from
  the Fulcio certificate's own OIDC extensions, never from anything the
  publish payload merely claims.
- **Never blocks the publish either way**: a missing, malformed, or
  cryptographically failed attestation is recorded (a failed attempt is
  still a real, visible fact: "someone tried to attach a bad
  attestation to this exact version") but doesn't 400/409 the publish
  itself; there's no policy-enforcement gate on this yet, matching
  `cache.Gateway.Scanner`/`Policy`'s existing "seam, not a hard gate"
  posture elsewhere in this codebase.
- Surfaces on the same package-detail lookup every other ecosystem's
  `attestations` field already uses (`GET .../artifacts/lookup`): a
  self-published package (`ecosystem=npm-published`) now also gets a
  real `cached_artifacts` catalog row (fixed alongside this feature; it
  didn't before), so it's actually reachable through that lookup at all.
- Gated by `entitlement.FeatureSLSAProvenance`: a downgraded org keeps
  serving whatever was already verified while licensed, same posture as
  SBOM/private-registry. `Extension.Provenance` is nil-safe: an
  unlicensed or OSS build just skips recognition, the publish still
  succeeds as if the attachment weren't there.
- Verified end-to-end against two real, live-fetched, mutually-consistent
  artifacts (the actual npm tarball for `sigstore@5.0.0` and its actual
  attestation from `registry.npmjs.org`), not fabricated fixtures.

A generic fallback API also exists
(`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance`) for
attaching evidence out-of-band: a tenant whose CI produced a bundle a
different way, or any other ecosystem's evidence.

### Advisory-driven quarantine: enterprise-only

Automatically quarantines or blocks a specific (package, version) tarball
fetch, driven by the advisory cache above: `enterprise/advisoryquarantine`.
A version's cached npm advisories changing (the periodic sweep, or a
live fetch: `internal/advisory.Resolver.OnChange`) re-evaluates a
`Verdict` for every tenant already caching that exact version
(`Evaluator.Evaluate`); `Checker.Check` enforces the last-computed verdict
at the tarball-fetch checkpoint, composed with `enterprise/artifactgovernance`'s
manual overrides (`compositeBlocklistChecker`,
`cmd/kurra/artifactgovernance_enterprise.go`): a manual override always
wins over an automated one, in either direction.

Opt-in per tenant, off by default, five `tenancy.EffectiveSettings` keys
(org always overrides tenant per key, same as every other settings key;
see `npm_upstream_url` above):

- `npm_advisory_quarantine_enabled` (bool): must be explicitly `true`;
  missing, `false`, or wrong-typed all mean disabled (every version
  Allow).
- `npm_advisory_quarantine_severity` (`"low"` / `"moderate"` / `"high"` /
  `"critical"`): the minimum advisory severity that quarantines a
  version (held back, not served, pending review). Missing or
  unrecognized: disabled.
- `npm_advisory_block_severity` (same four values, optional): the
  minimum severity that outright blocks a version instead of merely
  quarantining it; must be set at or above `npm_advisory_quarantine_severity`.
  Unset, unparseable, or set *below* the quarantine severity is treated
  as unset: quarantine-only, never auto-block.
- `npm_advisory_quarantine_block_first_pull` (bool, default `false`):
  see "Blocking on the *first* pull of a version" below. Deliberately
  separate from `npm_advisory_quarantine_enabled`: turning on
  sweep/live-audit-driven quarantine must never silently start adding
  latency to every cold pull.
- `npm_advisory_quarantine_fail_closed` (bool, default `false`): only
  consulted when `npm_advisory_quarantine_block_first_pull` is also
  `true`; see the same section below.

No dedicated write endpoint for these: set them through the existing
generic `PUT /api/v1/tenants/{tenant_id}/settings` (or
`.../organizations/{org_id}/settings`), the same "New settings key"
mechanism `npm_upstream_url` already uses; a third bespoke endpoint would
just be another way to write the same raw settings map. `GET
/api/v1/tenants/{tenant_id}/security/advisory-quarantine` lists a
tenant's current computed verdicts, so an admin can see why a version is
quarantined. See api.md.

Every sweep-driven quarantine/block *transition*, the decision on a
(package, version) actually changing, not every re-evaluation, writes an
`audit.Logger` entry (`Actor: "system:advisory-sweep"`, since there's no
authenticated principal behind a background sweep).

#### Blocking on the *first* pull of a version

By default, the mechanism above only ever has an opinion on a (package,
version) kurra has already fetched advisories for at least once: via
the periodic sweep, or some tenant's own live `npm audit` call. A real
npm client fetches the tarball *before* it runs `npm audit` (audit is
the last step of `npm install`, confirmed live against npm 11.19.0), so
without this setting, a genuinely new `(package, version)`'s *very
first* pull through kurra (by any tenant) is served unconditionally
before kurra has any opinion on it. Every pull after that is
blocked/quarantined correctly, before either a cache-hit is streamed
back or a cache-miss fetch is even attempted.

Setting `npm_advisory_quarantine_block_first_pull: true` closes that
gap: on a cache-miss verdict lookup (`Store.GetVerdict` reports nothing
computed yet), `Checker.Check` (for a tenant on the shared default npm
upstream only; a tenant with their own configured `npm_upstream_url`
never flows through the shared advisory cache this relies on) calls
`internal/advisory.Resolver.Resolve` for just this one pair inline,
under `KURRA_ADVISORY_SYNC_CHECK_TIMEOUT` (default 3s, unmeasured), then
feeds the result straight into `Evaluator.Evaluate`, gating *this*
request before `fetchUpstream`/`store.Put` ever run. If the pair happens
to already be cached (another tenant's audit call, or a sweep tick, beat
this request to it), this is a pure cache read: no extra upstream
latency at all.

A timeout or upstream error on that inline fetch fails toward
`npm_advisory_quarantine_enabled`'s existing degrade-gracefully posture
by default: **fail-open** (Allow, logged at warn level): the guarantee
becomes "very likely blocked on first pull," not airtight; a
flaky/slow `registry.npmjs.org` can still let one instance of a bad
package through once, caught by the very next pull or the next
completed sweep. Set `npm_advisory_quarantine_fail_closed: true` for the
opposite, airtight-but-less-available tradeoff instead: a timeout
blocks the pull outright (Block, no verdict persisted, since there's
nothing real to record, so the very next pull retries the check from
scratch) rather than risk letting a vulnerable package through.

**Rollout wrinkle:** turning this setting on for a tenant with an
already-large existing npm cache means every cache-*hit* request for an
artifact cached before quarantine (or this setting) existed also lacks
a computed verdict: this compute-on-miss branch fires on cache-hit
reads too, not just cache-miss fetches, until each already-cached
artifact has been hit once after the setting flips on. Self-healing
(each pair only ever pays this cost once, then it's cached forever),
but expect a real latency bump right after enabling it on a tenant with
a large pre-existing cache. Triggering a manual sweep run immediately
after enabling is a reasonable way to pre-populate verdicts ahead of
real traffic.

No cross-request/cross-tenant coalescing exists yet for this inline
fetch: two tenants (or two concurrent requests) cold-pulling the exact
same never-seen version at the same moment each independently call
`Resolver.Resolve` and each hit upstream: duplicate work, not a
correctness bug (the same already happens today for concurrent live
`npm audit` calls from different tenants).

## npm's own unpublish wire protocol (as verified live)

`npm unpublish <pkg>@<version>` does **not** send a single predictable
request shape, verified against real npm 11:

- If it's the package's **last remaining version**: `DELETE
  {pkg}/-rev/{rev}` (the whole-package form, path has no version segment
  even though only one version existed).
- If **other versions remain**: `PUT {pkg}/-rev/{rev}` with the full
  packument minus the removed version(s), the same shape
  `HandlePublish` also uses for `npm deprecate`, disambiguated by
  path (a `/-rev/` suffix means unpublish; a bare package name with no
  new `_attachments` means deprecate). npm CLI has already repointed
  dist-tags like `latest` away from the removed version client-side by
  the time this arrives. `unpublishViaPublishPayload` reapplies whatever
  `dist-tags` the payload carries.
- Either way, npm CLI **also** sends `DELETE
  {pkg}/-/{tarball-filename}/-rev/{rev}` against the removed version's
  own tarball attachment path, as a follow-up. The version (and its
  tarball) are already gone by the time this arrives: kurra just
  acknowledges it (`isNpmUnpublishAttachmentPath`).

None of this is documented anywhere in npm's own registry API docs; it
was reverse-engineered by observing a real client, before this moved into
`internal/npmhosted`.

## Missing features / known gaps

- Scoped-package `access` controls (`npm access`) aren't implemented:
  every published package is visible to any token for its tenant, there's
  no separate private/public/team-restricted state.
- `internal/npmpackage`'s `Store.PublishVersion`/dist-tag writes aren't wrapped in any
  additional integrity check beyond the DB's own unique constraints: a
  concurrent `npm dist-tag add` for two different tags on the same
  package is safe (`SetDistTag`'s transaction), but there's no
  equivalent of npm's real `_rev` optimistic-concurrency check (see
  `npmFakeRev`'s doc comment): a lost-update race between two
  simultaneous `npm deprecate` calls on the same version is possible,
  just not something real npm tooling normally triggers.
