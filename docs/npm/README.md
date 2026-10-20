# npm

npm is served per registry. A tenant has any number of npm registries, each
with a slug, and every npm URL is `/npm/<slug>/...`: point the client at
`registry=https://<kurra>/npm/<slug>/` (or `@scope:registry=` for one
scope). A registry is either a **mirror**, a pull-through cache in front of
`registry.npmjs.org` or any other npm registry (the registry's own upstream URL
and optional upstream credential), or **hosted**, where the tenant publishes
its own packages and kurra is the origin. Every tenant starts with a mirror
whose slug is `npmjs`, pointing at `registry.npmjs.org`. An unknown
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
`registry.MetadataAdapter`) metadata from the upstream of the resolved
mirror registry (`npm.NewForUpstream`, built per request);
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
instead: there's no upstream to fetch from or cache against. Every mirror
registry has its own upstream, its own credential and its own cache: the
registry id is part of the packument cache key and the mirrored tarballs are
stored under the registry's storage prefix, so two mirrors never share an
entry, even for the same package name.

A mirror refuses names that a hosted registry reserves or that the tenant has
ever published to a hosted registry: packument, per-version and tarball
requests answer 403 with `{"error": "..."}` naming the reason (a reserved
name, without saying which registry or tenant). The check runs before the
cache or the upstream is consulted, so content cached before the name was
reserved is not served either, and a stale packument is never served for a
denied name. If the check itself fails, the request fails (502) rather than
serving a name that might be hosted here. npm shows a hard `E403` and does
not fall back to another registry.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

### Mirror (registry.npmjs.org, or any npm upstream)

- Metadata live-proxy with tarball-URL rewriting, via
  `cache.Gateway.FetchMetadataLive` (`registry.MetadataAdapter`): rate-limited
  against the same per-upstream budget as the tarball path
  (`cache.upstreamLimiter`, one bucket per upstream host), with the
  registry's upstream credential attached the same way `fetchUpstream`
  attaches one for tarballs. `GET /npm/<slug>/<name>/<version>` returns that
  version's document, its `dist.tarball` rewritten the same way; any other
  path shape under a package is a 404.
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
- **Each mirror registry carries its own upstream**
  (`upstream_url` on the registry row, validated against the organisation's
  private-network allowlist when written and again at dial time) and an
  optional `upstream_credential_id` naming a shared upstream credential
  (`internal/upstreamcred`). The handlers build a `*npm.Adapter` per request
  from the row (`npm.NewForUpstream`; it holds no state, so nothing is
  cached) with its own rate-limit bucket (`npm.Adapter.UpstreamHost`). A
  credential is resolved for the caller's tenant by `Gateway.ResolveCredential`
  (the artifact carries `RegistryID` and `UpstreamCredentialID`): none
  configured is an anonymous fetch (recommended only for a public upstream),
  but a configured credential that cannot be resolved fails the request
  (502) with no upstream request. A credential header reaches only the
  upstream of the registry that references it. The mirror is path-addressed
  (`/npm/<slug>/`) rather than hostname-routed the way OCI/Helm
  mirrors are: an npm client just has one `registry=` URL in `.npmrc`.
  Tarball URLs in a document are rewritten when they point at the registry's
  upstream (whatever the scheme) or, for an upstream that serves tarballs from
  another host, when the path is the package's own `<name>/-/<file>`.
- Bearer-token inbound auth, verified live against a real `npm install`.
- `npm audit`'s security-advisory protocol: `POST
  -/npm/v1/security/advisories/bulk` and `POST
  -/npm/v1/security/audits/quick`. Backed by a shared, **non-tenant-
  scoped** advisory cache (`internal/advisory`, `Deps.Advisory`) whenever
  the mirror's upstream is `registry.npmjs.org`: each request is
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
  **A mirror of any other upstream always bypasses this cache entirely**.
  Live-proxied straight to its own upstream with its credential, uncached: a
  private upstream's advisory data isn't safe to fold into data shared
  across every tenant.
  Before any upstream or cache call, names the tenant hosts, that a hosted
  registry reserves, or that the tenant ever published are removed from the
  request and answered with no advisories (the root project's own name in
  `audits/quick` too; the dependencies of a removed package are still
  audited). If nothing is left, the request is answered locally. A lookup
  failure is a 502. An audit sent to a hosted registry is answered locally
  with no advisories, so no name of the tree leaves kurra.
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
  (`shasum` sha1 hex, which yarn classic needs, and `integrity` sha512) is
  always computed server-side from the bytes actually stored and is what the
  packument serves. The `dist.shasum` and `dist.integrity` a client sends are
  compared with the decoded tarball first: a mismatch (or a malformed value)
  is a `400` naming the field, and nothing is stored. Same "verify, don't
  trust" posture as OCI manifest push's referenced-blob check.
- Writes are classified before they are acted on (see "Write
  classification" below) and each class needs its own permission: publish,
  deprecate and dist-tag add/rm need `npm:publish`; unpublishing a version
  or a whole package, and the tarball acknowledgement that follows a
  version unpublish, need `npm:delete`, which `npm:publish` does not
  imply (a CI token that publishes cannot remove). A missing permission is
  a `403` with a JSON `error` naming it, never a `404`, because npm treats
  a 404 on unpublish as success and prints it. Reads stay gated purely by
  token validity like every other ecosystem, and `npm audit`'s POST needs
  only a valid token. Publish, deprecate and dist-tag
  add/rm additionally need the hosted-registry license
  (`entitlement.FeatureHostedRegistry`); without it they answer 403
  `{"error": ..., "code": "quota_exceeded"}`. Reads, tarball downloads
  and unpublish are never license-gated, so a lapsed organization keeps
  serving and can still remove what it published.
- `internal/npmhosted`'s own test suite covers publish/duplicate/
  read-only/tenant-isolation/dist-tags/deprecate/unpublish/lapsed-license against real
  HTTP requests through `api.NewRouter`, and drives a real `npm` client
  (publish, deprecate, dist-tag, owner, unpublish with and without the
  `npm:delete` permission) against the in-memory and the Postgres store
  when `npm` is installed.

### SLSA/in-toto build provenance: enterprise-only

`npm publish --provenance` (GitHub/GitLab trusted publishing) sends the
signed attestation bundle inline, as a second `_attachments` entry
alongside the tarball: no separate upload step, no extra CI tooling
beyond what a tenant's pipeline already runs. `HandlePublish` recognizes
it by its `<name>-<version>.sigstore` filename suffix and verifies it
with `enterprise/provenance.Ingester`, under the registry's `attestations`
setting (below):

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
- **A failed bundle is recorded**, not dropped: a bundle that is
  malformed or cryptographically invalid is stored as `failed` with the
  reason and the identity its certificate states (a failed attempt is
  still a real, visible fact: "someone tried to attach a bad
  attestation to this exact version"). On a failed row that identity is
  what the bundle claims, not a verified one.
- **The registry's `attestations` setting** decides what a bad or missing
  bundle does to the publish, as for a hosted PyPI registry: `ignore`
  drops the bundle, `accept` (the default) records it and never blocks the
  publish, `require-valid` refuses a publish whose bundle is missing
  (400), does not verify (400) or cannot be checked right now (502). Under
  `require-valid` the bundle is checked before the tarball is stored, so a
  refused publish stores nothing; a build with no verifier refuses every
  publish to such a registry (403).
- **Allowed publishers.** The registry's `attestation_publishers` is a list of
  patterns (`*` matches any run of characters; at most 200, of at most 256
  characters each) of which the bundle's signer must match one. The signer is
  the workflow the signing certificate names (the workflow URL and ref on
  GitHub Actions), else its source repository, else its subject, the same
  string a mirror's tenant list is matched against. A bundle that verifies but
  is signed by anyone else, or names no signer, is recorded as `failed` with a
  reason naming the signer and the allowed patterns, and `require-valid`
  refuses the publish. With no list any signer is accepted. The list is checked
  at publish only, so changing it does not re-judge earlier publishes; every
  change is audited (`registry.attestation_publishers`, with the list it
  replaced).
- Surfaces on the same package-detail lookup every other ecosystem's
  `attestations` field already uses (`GET .../artifacts/lookup`): a
  self-published package (`ecosystem=npm&hosted=true`) now also gets a
  real `cached_artifacts` catalog row (fixed alongside this feature; it
  didn't before), so it's actually reachable through that lookup at all.
- Gated by `entitlement.FeatureSLSAProvenance`: a downgraded org keeps
  serving whatever was already verified while licensed, same posture as
  SBOM/private-registry. `npmhosted.Handler.Provenance` is nil-safe: an
  unlicensed or open-source-only build just skips recognition, the publish
  still succeeds as if the attachment weren't there.
- Verified end-to-end against two real, live-fetched, mutually-consistent
  artifacts (the actual npm tarball for `sigstore@5.0.0` and its actual
  attestation from `registry.npmjs.org`), not fabricated fixtures.

A generic fallback API also exists
(`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance`) for
attaching evidence out-of-band: a tenant whose CI produced a bundle a
different way, or any other ecosystem's evidence.

### Advisory-driven blocking: enterprise-only

Automatically blocks a specific (package, version) tarball
fetch, driven by the advisory cache above: `enterprise/advisoryblock`.
A version's cached npm advisories changing (the periodic sweep, or a
live fetch: `internal/advisory.Resolver.OnChange`) re-evaluates a
`Verdict` for every tenant already caching that exact version
(`Evaluator.Evaluate`); `Checker.Check` enforces the last-computed verdict
at the tarball-fetch checkpoint, composed with `enterprise/artifactgovernance`'s
manual overrides (`compositeBlocklistChecker`,
`cmd/kurra/artifactgovernance_enterprise.go`): a manual override always
wins over an automated one, in either direction.

Opt-in per tenant, off by default, four `tenancy.EffectiveSettings` keys
(org overrides tenant per key, same as every other settings key, except
the severity, where the org value is a floor a tenant can only raise;
see the settings API in api.md). One set of keys applies to every
advisory source (npm's own advisories and OSV data):

- `advisory_block_enabled` (bool): must be explicitly `true`;
  missing, `false`, or wrong-typed all mean disabled (every version
  Allow).
- `advisory_block_severity` (`"low"` / `"moderate"` / `"high"` /
  `"critical"`): the minimum advisory severity that blocks a
  version. Missing or unrecognized: disabled.
- `advisory_block_first_pull` (bool, default `false`):
  see "Blocking on the *first* pull of a version" below. Deliberately
  separate from `advisory_block_enabled`: turning on
  sweep/live-audit-driven blocking must never silently start adding
  latency to every cold pull.
- `advisory_fail_closed` (bool, default `false`): only
  consulted when `advisory_block_first_pull` is also
  `true`; see the same section below.

No dedicated write endpoint for these: set them through the existing
generic `PUT /api/v1/tenants/{tenant_id}/settings` (or
`.../organizations/{org_id}/settings`), the same "New settings key"
mechanism every other tenant setting uses; a third bespoke endpoint would
just be another way to write the same raw settings map. `GET
/api/v1/tenants/{tenant_id}/security/advisory-verdicts` lists a
tenant's current computed verdicts, so an admin can see why a version is
blocked. See api.md.

Every sweep-driven block *transition*, the decision on a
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
blocked correctly, before either a cache-hit is streamed
back or a cache-miss fetch is even attempted.

Setting `advisory_block_first_pull: true` closes that
gap: on a cache-miss verdict lookup (`Store.GetVerdict` reports nothing
computed yet), `Checker.Check` (which skips a mirror whose `upstream_url` is
not the public npm registry, since the shared advisory data does not apply
to it) calls
`internal/advisory.Resolver.Resolve` for just this one pair inline,
under `KURRA_ADVISORY_SYNC_CHECK_TIMEOUT` (default 3s, unmeasured), then
feeds the result straight into `Evaluator.Evaluate`, gating *this*
request before `fetchUpstream`/`store.Put` ever run. If the pair happens
to already be cached (another tenant's audit call, or a sweep tick, beat
this request to it), this is a pure cache read: no extra upstream
latency at all.

A timeout or upstream error on that inline fetch fails toward
`advisory_block_enabled`'s existing degrade-gracefully posture
by default: **fail-open** (Allow, logged at warn level): the guarantee
becomes "very likely blocked on first pull," not airtight; a
flaky/slow `registry.npmjs.org` can still let one instance of a bad
package through once, caught by the very next pull or the next
completed sweep. Set `advisory_fail_closed: true` for the
opposite, airtight-but-less-available tradeoff instead: a timeout
blocks the pull outright (Block, no verdict persisted, since there's
nothing real to record, so the very next pull retries the check from
scratch) rather than risk letting a vulnerable package through.

**Rollout wrinkle:** turning this setting on for a tenant with an
already-large existing npm cache means every cache-*hit* request for an
artifact cached before advisory blocking (or this setting) existed also lacks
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

### Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how
tarball bytes reach clients, for mirrors and hosted registries. The default is
`proxy`: kurra streams every byte. See [Delivery mode](../delivery-mode.md) for
the setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of a tarball, `/npm/<slug>/<pkg>/-/<file>.tgz`, of at
  least `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or published
  (hosted) is a `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** packuments and per-version documents,
  `HEAD`, small tarballs, the audit routes, every tarball Yarn 1 asks for (see
  below), and everything when the tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401`, and a reserved or governance-denied
  package is refused (`403`, or `451` for a block), never redirected.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. npm, pnpm and Yarn 2 and later follow the `307` and send storage no
kurra token. Yarn 1 (classic) would send its registry token to the redirect
target too, so storage and its access logs would receive it (and S3 refuses a
request authenticated twice). kurra recognises Yarn 1 by its `User-Agent`
(`yarn/1.`) and always streams to it, metering those bytes as served, so a
registry in `redirect` mode serves Yarn 1 and newer clients side by side with
no setting to change. If clients cannot reach the bucket, keep `proxy`.

Integrity: the packument still comes from kurra and carries each version's
`dist.integrity` (sha512) and `dist.shasum`, which the client checks against the
downloaded tarball and the lockfile, so a tarball changed in the bucket is
refused. Redirected bytes are metered as `bytes_redirected`, streamed bytes as
`bytes_served`.

## Write classification

npm sends several different commands to the same URL shapes, and none of the
write wire formats is documented by npm; they come from the npm 11 client
source and from watching the real client. A hosted registry therefore
classifies every write by method, path and the shape of the body, never by
the URL alone (`internal/npmhosted/dispatch.go`). The path is read from the
escaped request path, so a scoped name is the same package whether the
client sends `@scope%2fname` or `@scope/name`.

| Request | Body | Command | Result |
|---|---|---|---|
| `PUT {pkg}` | has `_attachments` | `npm publish` | `201` |
| `PUT {pkg}` | `versions` and `_rev`, no attachment | `npm deprecate` | `200`, only each version's `deprecated` is applied |
| `PUT {pkg}/-rev/{rev}` | `versions` | `npm unpublish {pkg}@{version}` with other versions left | `200` when exactly one version is missing |
| `PUT {pkg}/-rev/{rev}` | only `_id`, `_rev`, `maintainers` | `npm owner add/rm` | `501`, nothing changed |
| `PUT {pkg}` or `{pkg}/-rev/{rev}` | has `users` | `npm star/unstar` | `501`, nothing changed |
| `DELETE {pkg}/-rev/{rev}` | none | `npm unpublish {pkg}` | `200` |
| `DELETE .../-/{file}/-rev/{rev}` | none | follow-up of a version unpublish | `200`, removes nothing |
| `POST -/package/{pkg}/access`, `PUT/DELETE -/team/...`, `POST -/stage/package/{pkg}` | any | `npm access`, `npm stage` | `501`, nothing changed |
| `PUT/DELETE -/package/{pkg}/dist-tags/{tag}` | JSON version string | `npm dist-tag add/rm` | `200` |

The 501 answers carry a JSON `error` saying the command is not supported,
because a fake success would make npm report a change that did not happen.
(The owner PUT used to be read as "unpublish every version that is not in
the body", which removed everything; it now changes nothing.) `npm owner add`
first looks the user up with `GET -/user/org.couchdb.user:{name}`; that
request is answered `400` with the same message, since npm retries a `5xx`
for over a minute before printing it. npm also retries a `501` to a `PUT` or
`DELETE` (`npm star`, `npm access grant`), so those print their message
after about 70 seconds.

### Hosted metadata

A hosted packument is built from the package's `ready` versions only. The
full document carries `_id`, `_rev`, `name`, `dist-tags`, `versions`, `time`
(`created`, `modified` and the publish time of every version, which `npm
install --before` and npm 11's `min-release-age` read: without it they
silently do nothing), `maintainers` (what the published manifests declare;
kurra has no owner model), `readme` and the `description`, `license`,
`homepage`, `repository`, `bugs`, `keywords` and `author` of the latest
version. Each version is its stored manifest with the server-derived `dist`,
`deprecated` and `hasInstallScript` (set when the manifest has a
preinstall, install or postinstall script); the readme lives only at the top
level.

`Accept: application/vnd.npm.install-v1+json` gets the abbreviated document
(`name`, `modified`, `dist-tags` and per-version install fields only, no
`time`, `_rev` or readme); everything else, and always `?write=true`, gets
the full one. Responses carry `Vary: Accept`.

The `ETag` is derived from the package row's id, revision and update time,
the registry's public URL (the tarball links depend on it) and the variant.
It is computed from the package row alone, before any version is read, so a
matching `If-None-Match` is a `304` after one indexed read. Rendered
documents are kept in a bounded in-process cache (32 MiB) keyed by that same
row identity, so a write makes older entries unreachable and nothing needs
invalidating; a miss reads the versions once.

`GET {pkg}/{version}` returns one version's document, and `{pkg}/latest` (or
any dist-tag) the version it names. `GET -/package/{pkg}/visibility` answers
`{"public": true}` for every name: `npm publish --provenance` without
`--access public` asks it (libnpmpublish's `publish.js`) and refuses
provenance for a package that is not public, and a hosted registry's content
is only reachable with a token anyway. Provenance bundles are verified and
recorded, but `dist.attestations` is not served yet.

### Revisions

The packument's `_rev` is `<revision>-<digest>`: the package's stored
revision, bumped in the same transaction by every write (publish, deprecate,
dist-tag change, unpublish), and a digest of the package id and revision.
Only the number is compared. `GET {pkg}?write=true` always returns the full
document with `_rev`, whatever `Accept` says (npm sends the abbreviated one
there). The writes that carry a `_rev` are compare-and-swap: deprecate (the
packument's `_rev`), the unpublish `PUT` and the whole-package `DELETE` (the
revision in the path). A stale one is a `409` with a JSON `error` and nothing
changes; a malformed one, or a deprecate without one, is a `400`. A publish
carries no `_rev` and is never refused for one, but it bumps the revision, so
an unpublish prepared before it is stale.

### Unpublishing one version

`npm unpublish {pkg}@{version}` reads the packument with `?write=true`, PUTs
it back to `{pkg}/-rev/{rev}` minus the version (and with `latest` and other
dist-tags already repointed), reads it again and sends `DELETE
{pkg}/-/{file}/-rev/{rev}` for the tarball (with a prefix that npm may cut by
the wrong length when its default registry has a different path, so only the
`/-/{file}/-rev/{rev}` tail is read). The server compares the body with what
it holds and removes the version only when exactly one version is missing and
the body lists no version the registry does not have; otherwise it answers
`409` and changes nothing. The removal, its tombstone and the dist-tag
changes go in one transaction, and the tarball is not deleted (see "Removal,
restore and purge"). The tarball `DELETE` is acknowledged without removing
anything. Whole-package unpublish is the `DELETE {pkg}/-rev/{rev}` form.

### Removal, restore and purge

An unpublish is a soft delete, whether it comes from `npm unpublish` (one
version or the whole package) or from an administrator:

- The version's row becomes `removed` (`removed_at`, `removed_by`). It leaves
  `versions`, `dist-tags` and both packument variants, `GET {pkg}/{version}`
  and its tarball are `404` at once (the tarball route looks up the ready
  version row first, so a blob in storage alone is never served), and a
  permanent `removed` tombstone on the canonical name and version is written
  in the same transaction. `latest` (and every other tag) never points at a
  removed version: tags at it are dropped and `latest` falls back to the
  highest stable ready version (the highest prerelease if there is no stable
  one). The tarball is not deleted. Deprecating is never a removal.
- A whole-package unpublish removes every version but keeps the package row,
  so the name stays with the registry; a package with no ready version
  answers `404`, and a new version can be published at once (no waiting
  period). Publishing a removed name and version, in any spelling (`1.0.0`,
  `v1.0.0`, `=1.0.0`, `1.0.0+build`), is a `409` with a JSON `error`.
- Restore (`POST .../registries/{id}/npm/restore`, `registries:admin`) brings
  a removed version back inside the registry's `retention_days` (default 30)
  counted from its removal: the version is `ready` again, its removed
  tombstone is cleared, the revision is bumped and `latest` points at it again
  when it is the highest stable version. Past retention, or after a purge, it
  is a `409`. Other dist-tags are not restored.
- Purge (`POST .../registries/{id}/npm/purge`, `registries:hard_delete`)
  deletes the tarball of a removed version (or all removed versions of a
  package) and marks the row `purged`, keeping a permanent `purged` tombstone
  that is never cleared. A ready version cannot be purged (remove it first).
  Repeating a purge repeats the tarball delete.
- Admin removal (`POST .../registries/{id}/npm/remove`, `npm:delete`)
  removes one version or, without `version`, the whole package. The npm admin
  routes sit in the registries admin namespace, next to the registry's own
  `restore` and `purge`, with the package name in the JSON body because scoped
  names do not fit a path segment; see api.md.
- None of these checks the license: a lapsed organization can still unpublish,
  remove, restore and purge. Each is audited through the governance seam:
  `hosted.delete` (`state=removed`, `via=admin` for administrators),
  `hosted.restore`, `hosted.purge`.
- Purging a whole registry also deletes its npm packages and versions
  (`registries.PurgeHook`; the tombstones stay).

### Namespace and trust

Which names a hosted registry accepts, and what that does to the tenant's
mirrors:

- **Strict mode.** A hosted registry has strict mode on by default: a publish
  of a name that no reservation of that registry covers is refused with `403`
  and the JSON `error` npm prints (naming the name, saying no reservation
  covers it and that a `registries:admin` user must reserve it or turn strict
  mode off); nothing is stored or recorded. A reservation is a scope
  (`@acme`, which covers every `@acme/x`), an exact name (`left-pad`,
  `@acme/widget`) or an unscoped glob (`acme-*`). With strict mode off every
  name is accepted. Reservations are explicit (publishing never reserves) and
  unique across the organisation for an organization-wide reservation (a tenant
  admin's binds only its own tenant). The check runs before the body is
  inspected and needs the hosted-registry license like the rest of publish.
- **Ever-hosted record.** Every published name enters the tenant's
  ever-hosted record (see the admin API), and the tenant's npm mirrors answer
  `403` for it on every route: the packument, a version, the tarball (also a
  copy cached before) and `npm audit`, which drops the name before anything
  is sent upstream. The record is written after the version becomes `ready`,
  not inside its transaction, because it lives in another store and a failed
  publish must not leave a name behind. Recording is idempotent, so it is
  retried (three attempts) and repeated by every later publish of the name;
  if it still fails the publish stands, the failure is logged and audited as
  `ever_hosted.record_failed`, and the name is covered by the reservation
  that strict mode required in the meantime. The same name in two hosted
  registries of one tenant is fine: the record holds it once, against the
  registry that published it first.
- **Guardrail against shadowing a public package.** Publishing or reserving a
  name that a mirror serves would make every mirror of the tenant refuse it
  from then on. So a publish of a name that is not yet in the ever-hosted
  record, and the creation of an exact-name reservation, first ask every npm
  mirror of the tenant whether its upstream has the name: `GET
  {upstream}/{name}` (a scoped name as `@scope%2fname`) with the abbreviated
  packument `Accept`, using the mirror's own credential, the same upstream
  client and private-network checks as the mirror, the per-upstream rate
  limiter and backoff, a 5 second timeout and a bounded body read; read
  traffic only. Mirrors that share an upstream and a credential are asked
  once. `200` means found, `404` means not found, anything else (an error, a
  timeout, a throttled upstream, a credential that cannot be resolved) means
  that upstream could not answer.
  - Found on any mirror: `409` with a JSON `error` naming the mirror and
    saying a `registries:admin` user must record a `shadow_public_override`
    for the name first. npm 11.19 prints the body of this `409` just as it
    does for a `403` (`npm error 409 Conflict - PUT <url> - <error>`).
  - Not found everywhere: it goes ahead.
  - An upstream could not answer: kurra's own records of that mirror decide,
    a packument it fetched (held in memory) or any artifact it cached under
    the mirror's prefix. A record means refusal as above (the message says the
    upstream could not be reached); no record means the guardrail fails open:
    the publish or reservation goes ahead, the response carries a
    `warnings` entry and a `guardrail.probe_unavailable` audit event names the
    name and the mirrors that failed.
  - A scope or glob reservation has no exact name to ask about, so it only
    warns (`guardrail.public_prefix`, in the response and the audit log) and
    is created. A scoped name published under a scope reservation is still an
    exact name and is checked at publish.
  - The override is a per-name setting (`shadow_public_override`: who set it
    and when) that only `registries:admin` can record, through the admin API
    or with `shadow_public_override: true` on an exact-name reservation. A
    name with an override is not asked about again, so later publishes (which
    npm cannot annotate) go through. It is audited, needs the hosted-registry
    license to set, and can be removed whatever the license state.
- **Releasing a name.** `DELETE .../ever-hosted` removes a name from the
  record so the mirrors can serve it again. It needs no confirmation when
  every version of the name is purged in every hosted npm registry of the
  tenant (`internal/npmpackage`'s `AllVersionsPurged`: a ready, pending or
  merely removed version counts as left); otherwise it needs `confirm=true`.
  A reservation that still covers the name keeps denying it. It works during
  a license lapse.
- **Cross-registry rules.** A reservation is refused (`409`) when it covers a
  package another hosted registry of the tenant already holds (an
  organization-wide reservation also checks the other tenants; a
  package whose versions are all purged no longer holds its name); the
  message names the registry only when it belongs to the same tenant.
- **License lapse.** Publish, reservation edits, strict mode changes and
  overrides need the hosted-registry license; removal, restore, purge, ever-
  hosted release, override removal and reservation removal do not.

### Audit

Every hosted write is recorded through `internal/hosted` (the governance
seam) with the registry id, package, version, actor and an `outcome`
(`success`, `refused`, `conflict`, `unsupported`, `failed`): `hosted.publish`,
`hosted.deprecate`, `hosted.dist_tag`, `hosted.delete` (version or whole
package), `hosted.restore`, `hosted.purge`, `hosted.unpublish_ack`, and
`hosted.refused` for an attempt that changed nothing (owner, star, access,
stage, missing permission, stale revision, license, strict mode, the
guardrail). The reaper records `hosted.pending_reaped` (see data-model.md).
The namespace rules add `guardrail.probe_unavailable`,
`guardrail.public_prefix`, `shadow_override.set`, `shadow_override.remove`,
`ever_hosted.release` and `ever_hosted.record_failed`.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For npm, the publish time is the version's entry in `time` in the package document. A version that is too new stays in `versions`,
marked `deprecated` with a message that names the policy and the age it requires; tags that point at it are dropped and `latest`
moves to the newest stable version that is not marked. npm and pnpm prefer a version that is not deprecated when a range allows
one, so `npm install` resolves to the newest version that is old enough, while an exact pin reaches the tarball and is refused with
`451` and the same message (`npm ci` fails the same way).
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

## Missing features / known gaps

- Scoped-package `access` controls (`npm access`), owners (`npm owner`) and
  stars (`npm star`) aren't implemented and answer 501 (see "Write
  classification"): every published package is visible to any token for its
  tenant, there's no separate private/public/team-restricted state.
  `npm star` and `npm access` otherwise answer 501 after their lookups, and
  the client prints the message after its own retries.
- `dist-tag add/rm` carries no `_rev` and is not compare-and-swap; two
  concurrent tag changes are serialized by the package row lock and both
  apply, bumping the revision once each.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  |  |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  |  |
| Registry signature | ● Covered |  | Registry signature: the registry's signature over the package metadata. npm has no publisher signature on a tarball. |
| Build attestation | ● Covered | Public upstream | Sigstore build provenance, for packages from the public registry. |
| Digest check | ● Covered |  | The dist.integrity (SHA-512, or SHA-256) in the package's metadata. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | — Not offered |  | An npm publish carries no publisher signature to check. |
| Build attestation | ○ Partial | Enterprise | The Sigstore provenance bundle of `npm publish --provenance` is verified against the published tarball under the registry's attestations setting (ignore, accept or require-valid), when the build can verify it. A bundle that fails or cannot be read is recorded as failed. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
