# The gateway: controls

Every control on the proxy and caching path: what it protects, where it lives, when it runs, what it does when it cannot
decide, and what the client sees. The order within each group is the order the code runs them. For the same thing as
diagrams see [flows.md](flows.md); for the invariants these add up to see [README.md](README.md#invariants).

Paths are relative to the repository root. They name a file and a function rather than a line, because lines drift.

## Which controls run where

`●` runs, `○` runs in a reduced form (the cell says how), `—` does not run.

| Control | Hit | Miss | Package document |
| --- | :---: | :---: | :---: |
| [Token, tenant, registry scope, permission](#identity-and-access) | ● | ● | ● |
| [Tenant rate limit](#identity-and-access) | ● | ● | ● |
| [Mirror name denial](#name-denial-dependency-confusion) | ● | ● | ● |
| [Ecosystem disabled](#ecosystem-disabled) | ● | ● | ● |
| [Reputation](#reputation) | ● | ● | ● |
| [Blocklist](#blocklist-governance-advisory-license) | ● | ● | ○ refused versions stay listed and are refused at download; npm and PyPI listings mark them with the reason |
| [Minimum release age](#minimum-release-age) | ● | ● | ○ too-new versions stay listed and are refused at download; npm and PyPI listings mark them with the reason, in the eight ecosystems the policy covers |
| [Registry signature policy](#upstream-verification-signature-and-attestation) | ● stored record | ● fresh record | — |
| [Attestation policy](#upstream-verification-signature-and-attestation) | ● stored record | ● fresh record | — |
| [Expected digest](#integrity) | — verified when stored | ● before serving | — |
| [Package-facts re-check](#package-facts-re-check) | — | ● | — |
| [Coalescing](#upstream-protection) | — | ● | ● |
| [Backoff, rate limit, quota, credential](#upstream-protection) | — | ● | ○ rate limit and credential; backoff and quota where the ecosystem opts in |
| [Outbound address guard](#outbound-address-guard) | — | ● | ● |
| [Tenant-scoped storage](#storage) | ● | ● | n/a |

Every miss is the fill, whatever `fetch_mode`, `fetch_mode_overrides` or a Docker mirror's `blob_fetch_mode` says:
the retired `direct` is still accepted and means `cache_first` (see [Fetch modes](flows.md#fetch-modes)).

A "hit" is not exempt from anything that depends on the name or on the stored record. What a hit skips is what the
earlier fetch already established about the bytes. The name-keyed and policy columns above are one function,
[`clearToServe`](../../internal/cache/gates.go), run by every path that serves a stored object: a hit, a `HEAD`, a
cold fetch and a request that waited on one. `TestNameGates_RefuseOnEveryPath` switches each name-keyed control on in
turn and asserts that every one of those paths refuses.

## Which ecosystems each control covers

Each cell answers two questions: does the ecosystem offer the mechanism, and does kurra use it. A control kurra does not
use for an ecosystem does nothing there, and neither does a setting for it. The legend below separates an ecosystem
with nothing to check from one with something kurra does not check yet.

The console shows the same table next to the settings. `GET /api/v1/control-coverage` returns it with, for each cell, the
cause (`ecosystem` or `kurra`), what it needs and a note, and, under `hosted`, what each ecosystem's hosted registry
checks at publish. Each ecosystem's own page repeats its row.

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes. A **hosted** registry is one kurra is the origin of, and kurra checks what is published to it, against keys registered on that registry.

| Ecosystem | Name reputation | Minimum release age | Advisory blocking | License policy | Registry signature | Build attestation | Digest check |
| --- | :-: | :-: | :-: | :-: | :-: | :-: | :-: |
| npm | ● | ● | ● | ● | ● | ● | ● |
| pypi | ● | ● | ● | ● | — | ● | ● |
| maven | ● | ● | ● | ● | ● | ● | ○ |
| nuget | ● | ● | ● | ● | ● | — | ● |
| go | ● | ● | ● | ● | ● | — | ○ |
| cargo | ● | ● | ● | ● | — | — | ● |
| rubygems | ● | ● | ● | ● | ✕ | ● | ● |
| composer | ● | ● | ● | ● | — | — | — |
| terraform | ● | ● | — | — | ● | — | — |
| apt | — | ● | ● | — | ● | — | ● |
| rpm | — | ● | ● | ● | ● | — | ● |
| apk | — | ● | ● | ● | ● | — | ✕ |
| docker | ● | — | ○ | — | ● | ● | ○ |
| helm | ● | ○ | ✕ | — | ● | ○ | ○ |
| homebrew | — | ✕ | ● | ● | — | ✕ | ● |

| Mark | Ecosystem offers it | kurra uses it | Meaning |
| :-: | :-: | :-: | --- |
| ● | Yes | Yes | **Covered.** kurra checks it. |
| ○ | Yes | In part | **Partial.** kurra checks part of it; the detail says which. |
| ✕ | Yes | No | **Gap.** The ecosystem has the mechanism and kurra does not use it. |
| — | No | | **Not offered.** The ecosystem has no such mechanism, so there is nothing to check. |

A setting for a control does nothing where the mark is ✕ or —.

Three kinds of evidence are checked. One policy judges the first two, so they share the Registry signature column, and each entry's detail names its kind.

- **Registry signature**: made by whoever runs the registry, over its metadata or its index.
- **Package signature**: made by the publisher or the distribution, over a package or its checksums.
- **Build attestation**: a signed statement of how a file was built. The provenance it carries (repository, ref, workflow, run) is covered wherever an attestation is.

An entry can need something first, named in the Needs column of the ecosystem's page: **Keys you register** (public keys the tenant registers on the registry; nothing is judged until one is), **Public upstream** (only when the upstream is the ecosystem's public registry), and **Enterprise** (the check is part of the enterprise build).

A mirror records the result of a signature or attestation check in every build. Refusing a file on it is a policy: the tenant's registry signature and build attestation policies for a mirror (enterprise), a hosted registry's own settings for a hosted one.

### Hosted registries

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Ecosystem | Registry signature | Build attestation |
| --- | :-: | :-: |
| npm | — | ○ |
| pypi | — | ○ |
| maven | ● | ○ |
| nuget | ✕ | — |
| go | — | — |
| cargo | — | — |
| rubygems | ✕ | ✕ |
| composer | — | — |
| terraform | ○ | — |
| apt | ○ | — |
| rpm | ● | — |
| apk | ● | — |
| docker | ✕ | ✕ |
| helm | ○ | ✕ |
<!-- controlcoverage:end -->

## Failure posture

Every control decides what happens when it cannot decide. The choices differ on purpose.

**Fail secure: an error refuses the request.**

| Control | Why it fails secure |
| --- | --- |
| Reputation | A typosquat detector that switches itself off on error is worse than none |
| Minimum release age | A control that opens when its data is unavailable does not hold |
| Registry signature policy, attestation policy | Same reasoning; the policy decides from a stored record, so this adds no upstream dependency to a hit |
| Expected digest lookup | With no digest to check, storing the bytes would leave them unverified in front of every later client |
| Upstream credential | A credential that is configured but cannot be resolved fails the fetch; it never degrades to an anonymous request |
| Mirror name denial | If the check cannot run the request fails with `502`, rather than serve a name that might be hosted here |
| Integrity mismatch | Never cached, never served |

**Fail open, or neither: an error does not refuse.**

| Control | Why it fails open, and what bounds it |
| --- | --- |
| Blocklist lookup | A governance-store hiccup degrades to "ungated", not "every fetch fails", but only for an artifact with no block on record: a lookup that fails keeps enforcing the last **block** this instance held for it, for up to 24 hours past its 30-second life. An allow it held is not used while the lookup fails, so a default tenant is served and a `governance_fail_closed` tenant is refused. A block returned by any checker always outranks another checker's failure. A tenant can have the whole lookup fail closed with `governance_fail_closed`, which covers every hosted read too (a hosted file, chart, image layer or PyPI sidecar); hosted apt and apk packages only flag a blocked package and are served regardless. Separately, an advisory first-pull lookup that errors or times out, or a distro package that cannot be read, can fail closed with `advisory_fail_closed`; a failed read of the stored verdict or of the settings still allows |
| Ecosystem disabled | A settings lookup error must not start blocking an ecosystem nobody disabled |
| Refused-version lookup for listings | Marks nothing; the download gate is the backstop |
| Catalog, usage, health, audit recording | Best effort. A bookkeeping failure never turns a served response into an error |

The asymmetry is the policy: controls whose job is to *refuse* (reputation, age, signature, attestation) refuse when
unsure. The blocklist is an operator's list of known-bad things, so an outage in the list's own store does not take the
registry down with it.

## Identity and access

**What it protects.** Who may pull from which registry, and how fast.

| Step | Code | Behaviour | Client sees |
| --- | --- | --- | --- |
| Token | [`withToken`](../../internal/api/auth_middleware.go), `VerifyToken` in [internal/auth/postgres](../../internal/auth/postgres/postgres.go) | The token is looked up by its SHA-256 hash. Revoked and expired tokens, and tokens of a deleted tenant, do not verify. A token is bounded by its owner's *live* role, so a downgrade reaches tokens already issued | `401` |
| Registry resolution | [`ResolveRegistry`](../../internal/api/registry_resolution.go) | The slug is looked up among **the token's own tenant's** registries only. A removed registry looks like an unknown one | `404` |
| Registry scope | `mayUseRegistry` in [registry_scope.go](../../internal/api/registry_scope.go) | A token limited to chosen registries may use only those; an unrecognised scope fails closed | `403` |
| Permission | `RegistryPermission` | The ecosystem's pull permission, intersected with the token's own permission subset and the role ceiling | `403` |
| IP allowlist | `checkUpstreamAccess`, [`WithUpstreamAccess`](../../internal/api/registry_resolution.go) | Per-registry caller allowlists, applied to hosted registries and mirrors | `403` |
| Tenant rate limit | [`TenantRateLimit`](../../internal/api/ratelimit_middleware.go), [`PrincipalLimits`](../../internal/api/principal_limits.go) | Token bucket (requests per second and burst) plus a cap on requests in flight, L, per tenant. Defaults `KURRA_TENANT_RATE_LIMIT=100`, `KURRA_TENANT_RATE_BURST=200`, `KURRA_TENANT_CONCURRENCY_LIMIT=20`; a tenant or organization overrides with `rate_limit_rps`, `rate_limit_burst`, `rate_limit_concurrency`, and `0` turns a dimension off. With Valkey and the distributed-runtime license the bucket is shared across instances and the cap is divided between the live replicas, each allowing its share rounded up; everything below is of that share. **Shared between principals:** a principal is a user, a service principal (every token a workload identity mints for it is one) or a token alone; a request naming nobody would be its client's address, as `KURRA_TRUSTED_PROXIES` resolves it. A quarter of the cap, R (at least one), is kept for light principals: one holding R or more slots takes another only while the tenant holds fewer than L − R, or while no other principal holding fewer than R was refused a slot or waited for one in the last 10 s, so a developer's requests start beside a CI fleet and a principal alone loses nothing. A quarter of the burst is kept the same way: a principal that took a quarter of the burst or more in the last 10 s takes a token that leaves less than a quarter only while no other principal that took fewer was refused one in that time; otherwise it is refused and its token refunded. An admitted request asks the bucket once, Valkey included; that refusal asks twice. These records are kept per replica and forgotten after 10 minutes idle. **Parking:** a request waiting on a fill hands its slot back until the fill has a byte for it (the first flushed byte of a [tail](flows.md#the-digest-pinned-tail), or the committed file), then waits for a slot again under the same rule, the principal resumed fewest times first, for as long as its client stays; a client that leaves takes nothing. Resumed requests count against L like any other, and hits, tails being read and kurra's own upstream calls never park. A tenant has at most 4L requests parked and a principal 2L; past that a miss is refused before it starts a fill. The inbound concurrency so bounds what streams, and the upstream queue bounds and parked caps bound misses. `ratelimit.rejections` counts refusals by tenant and reason (`rps`, `concurrency`, `principal_rps`, `principal_concurrency`, `queue_full`), and `ratelimit.inbound.requests` each tenant's requests on the replica holding a slot (`state=held`) or parked (`state=parked`); neither is by principal | `429`, `Retry-After` (1 s for a slot or the parked cap; the bucket's own wait, or for `principal_rps` the time to refill to a quarter, at least 1 s), `X-RateLimit-*` |

Failure posture: a bad credential or scope is a refusal, but an *error in a lookup* is not always one. A resolver or
allowlist lookup that errors ends the request with `500`. A tenant-settings lookup that errors inside the rate limiter
falls back to the default limits and still enforces them. When the Valkey-backed limiter errors it falls back to the
local one.

## Name denial (dependency confusion)

**What it protects.** A mirror must never answer for a name the tenant publishes itself, or a public package could shadow
an internal one.

- **Where.** [`reservations.Denier.MirrorDenied`](../../internal/reservations/deny.go), called by each ecosystem's mirror
  handler (for npm, `checkNpmMirrorDenied` in [npm.go](../../internal/api/npm.go)).
- **When.** Before the cache or the upstream is consulted, on packages, versions and artifacts alike. So content cached
  before a name was reserved is not served either, and a stale document is never served for a denied name.
- **Denied when** a reservation in the organization covers the name (`registry_reserved_names`), or the tenant has ever
  published it to a hosted registry (`ever_hosted_names`). The reason does not say which registry or tenant. Two
  exceptions: the ever-hosted rule is not applied to hostname-addressed registries or to classic Helm (they have their
  own addressing), and Go's toolchain module (`golang.org/toolchain`) is never denied.
- **Client sees** `403`; `404` for NuGet, whose clients treat a `404` as "not in this source" and try the next one.
- **On error** the request fails with `502`. The decision is cached for 10 seconds and evicted when a reservation changes.

## Ecosystem disabled

**What it protects.** An organization can block adoption of an ecosystem until it has been reviewed.

- **Where.** [`checkEcosystemEnabled`](../../internal/cache/disabled_ecosystems.go) in the gateway, which is the
  control, and a handler-level [`checkEcosystemEnabled`](../../internal/api/gateway.go) that answers before any other
  work. Setting `disabled_ecosystems` (a list). An organization's value overrides the tenant's.
- **When.** First among the name-keyed controls in `clearToServe`, so every path that serves or fetches an object runs
  it, and at the start of every live package-document fetch, so a document is refused as a file is.
- **Client sees** `403`.
- **On error** allows (fails open). A denylist, not an allowlist: every ecosystem stays reachable by default.
- **Coverage.** Every route that serves an artifact or a package document is covered, npm's included, by the gateway's
  own check; the handler check only answers sooner.

## Reputation

**What it protects.** Typosquatting and name abuse (`reqests` for `requests`), judged on the name alone.

- **Where.** Twice, deliberately. The API pre-gate [`checkReputationGate`](../../internal/api/gateway.go) runs before
  the cache or upstream is touched. The gateway runs [`checkReputation`](../../internal/cache/namechecks.go) again on the hit
  path and the cold-fetch path, so a verdict that changed in between, or a caller that reaches the
  gateway directly, cannot slip a since-blocked name through.
- **Verdicts.** `Block` refuses. `Warn` serves the request and adds an `X-Kurra-Security-Warning` header.
- **Setting.** `reputation_action` decides what a likely lookalike gets: `warn` (the default) serves it with the header, `block`
  refuses it. An organization's `block` is a floor: a tenant cannot set `warn` under it (422). A name the detector only finds
  suspicious is served with the header either way.
- **On error** refuses (fails secure), with the reason `reputation check failed`.
- **No data.** A name is compared with a list of popular names for its ecosystem. For an ecosystem the checker has no list
  for, every name passes, which is not a judgement of the name. That is reported rather than shown as clean: the check's
  span carries `reputation.data_available=false`, the counter `cache.reputation_unchecked` counts the names let through (by
  ecosystem), and the artifact detail reports the reputation status `no_data`, which the console shows as "Not checked".
- **Matching.** The lists are snapshots of each ecosystem's most popular names, generated from the registry's own ranking
  where it has one and from a public dataset where it does not (npm, PyPI, RubyGems, Maven, Go), and reviewed in the
  repository (`make popular-names`). A ranking by downloads favors packages installed as dependencies, so a hand-kept
  `<ecosystem>_pinned.txt` puts the best-known names (npm's `vue` and `jquery`, PyPI's `tensorflow`) at the head. A name
  on the list is never a lookalike of another. Only the
  500 most popular names are what a lookalike is matched against: squatters aim at the packages everyone installs, and
  against thousands of names an ordinary package is a few edits from one at random. Names are compared as the registry
  knows them (PyPI's PEP 503 form, Cargo's `-` and `_` as one, a Go module without its `/vN`, a Docker image without
  Docker Hub's host and `library/`), and these are not taken for imitations: other packages in a namespace one
  publisher owns (an npm scope, a Docker or Terraform namespace, a Maven group, a Go module's owner), versions of one
  family that differ only in numbers (`polyfill-php72` and `polyfill-php73`), and names under five characters.
  `make popular-names MEASURE=1` reports how many of the packages ranked just below a list the check would flag.
- **Client sees** `403` in plain text (not `451`: this is a name-abuse refusal, not a legal-style block).
- **Evidence.** Indexed in `blocked_artifacts` under gate `reputation`, whichever of the two checks refused it.

## Blocklist (governance, advisory, license)

**What it protects.** Known-bad or unwanted artifacts, from any of three sources, behind one call.

- **Where.** [`Gateway.checkBlocklist`](../../internal/cache/namechecks.go) calls `Gateway.Blocklist`, which is a
  [`CachedBlocklistChecker`](../../internal/cache/cachedblocklist.go) wrapping the composite checker built in
  [`internal/governance`](../../internal/governance/blocklist.go). The composite combines a **manual override** store
  ([`internal/artifactgovernance`](../../internal/artifactgovernance), every edition) with the **automatic** checkers an
  edition adds: in Enterprise, the advisory checker (driven by synced OSV and npm advisories), the license checker and
  the container image checker. Without them, manual blocks and exceptions are the whole blocklist.
- **When.** On a hit, and before a cold fetch. A block applies to an artifact that was cached
  before it was blocked: the object stays in storage and the request is refused.
- **Precedence.** A manual override wins in either direction. Among automatic checkers the most severe decision wins,
  with reasons from that tier. An allow limited to one gate waives only that gate. See
  [Block decisions](flows.md#block-decisions). Across a failure the order is block, then failure, then allow: every
  automatic checker is asked even after one fails, a block any of them returns is the result (a failure of another is
  logged and dropped), and only when nothing blocks does the failure reach the gateway, which applies the tenant's
  posture. A failure is never waived by a scoped allow. If the manual override cannot be read, an automatic block still
  stands, even over a manual allow that exists, until the override is readable and the cached verdict (30 seconds)
  expires.
- **Gates recorded** (`internal/policy`): `governance` (manual), `advisory`, `advisory_unavailable` (fail-closed advisory
  check), `license`, `reputation`, `min_age`, `signature`, `attestation`.
- **On error** allows (fails open) by default, with a trace attribute recording the fallback, after the last-known
  block has been tried (see [freshness](#blocklist-governance-advisory-license) below). A tenant or organization can
  set `governance_fail_closed: true` to refuse instead: the request then gets a `503` with `Retry-After`
  (`ErrBlocklistUnavailable`) and nothing is recorded or fetched. This applies to hosted reads as it does to mirrors,
  and the console download reports it as `not_available`. When the settings lookup itself fails (an outage of the
  shared database does both), the setting this instance last read for the tenant applies, however old, until a settings
  write evicts it; a tenant it never read counts as not set. The advisory checker has its own per-tenant switch (`advisory_fail_closed`) for its source lookup. The switch is
  settable through the settings API; there is no control for it in the console yet.
- **Client sees** `451` with the reasons joined.
- **Listings.** A version a manual block refuses is marked or left out of the client's listings as they are served, so
  a range never selects it; the console keeps listing it. See [governance blocks](#governance-blocks).
- **Freshness.** Decisions are cached for 30 seconds, evicted on verdict change, manual override and settings write, on
  every instance when Valkey is configured. See [Keeping decisions fresh](flows.md#keeping-decisions-fresh) and
  [data-model.md](data-model.md#in-process-caches).

### Advisory blocking in detail

Settings (tenant or organization): `advisory_block_enabled`, `advisory_block_severity` (`low`, `moderate`, `high`,
`critical`; the organization sets a floor a tenant cannot go below), `advisory_block_first_pull`, `advisory_fail_closed`.

- A **sweep** re-evaluates every cached version against the synced OSV data (synced in every edition; the sweep itself is enterprise) and stores a verdict per tenant, name and
  version (`advisory_verdicts`). The check reads that stored verdict.
- With **first-pull checking** on, a version with no stored verdict is evaluated inline, within a short timeout, before
  it is fetched. This is what stops a vulnerable package on its first pull rather than after the sweep.
- A timeout or error in that first-pull lookup allows by default, or refuses with `advisory_unavailable` when
  `advisory_fail_closed` is set (and first-pull checking is on). The switch covers only that lookup and the distro
  package that cannot be read; an error reading a stored verdict, the settings, or the entitlement allows regardless.
- Distro packages (apt, apk, rpm) are matched by **source package** and **release**, not the binary name. A verdict is
  keyed by the version without its epoch so a pull (which sees only the file name) and the sweep (which reads the
  package) land on one record. A package whose release is unknown is neither refused nor recorded as clean.
- **Not covered: Docker, Helm and Terraform** (see [known gaps](#known-gaps-and-by-design-differences)). They report
  "not available", not "none known".

### License checking in detail

A tenant sets an SPDX allow-list or deny-list; the check (`enterprise/licensecompliance`) resolves the license of the
exact version being pulled and refuses it under the `license` gate when the list says so. The license a package declares
is read as an SPDX expression and each license in it is judged against the list:

- `AND` needs every license to be acceptable, `OR` only one (the consumer chooses), and `WITH` binds tighter than `AND`,
  which binds tighter than `OR`. Operators are case-insensitive and any white space separates tokens, so `mit and gpl-3.0-only`
  is read like `MIT AND GPL-3.0-only`. A deny-list of `GPL-3.0-only` therefore refuses `MIT AND GPL-3.0-only` and allows
  `MIT OR GPL-3.0-only`.
- Versions follow the SPDX ranges: `GPL-3.0`, `GPL-3.0+` and `GPL-3.0-or-later` all reach a `GPL-3.0-only` entry (and so does
  `GPL-2.0-or-later`, which may be used under version 3). Deprecated ids that carry an exception in their name
  (`GPL-2.0-with-classpath-exception`) are read as the license with that exception.
- A deny entry without an exception matches the license whether or not the package adds one (an exception never cures a
  denied license). An entry that names an exception (`GPL-2.0-only WITH Classpath-exception-2.0`) matches only that exception.
  An allow entry without an exception accepts the license with any valid exception.
- A `LicenseRef-` license is judged only by an entry of the same name: under a deny-list it cannot be told apart from a
  denied license, under an allow-list it is not on the list.
- Each list entry is one license (optionally with an exception); `AND`/`OR` in an entry is refused with a 422. At most 200
  entries of 128 bytes; entries are trimmed and de-duplicated. A declared license over 1 KiB, nested deeper than 16
  levels or naming more than 32 licenses is not read.

A license the check cannot read is **unknown**: a missing license, a free-text one (`GPLv3`, `SEE LICENSE IN ...`,
`UNLICENSED`), an id that is not SPDX, an expression it cannot parse, a registry that could not be reached, or an apk or
RPM file that could not be opened. What happens is the policy's `unknown_action`: `block` (the default, also when the field
is absent or unrecognised) refuses it, with the reason "license unknown or unparseable; the tenant's policy refuses
packages whose license cannot be read"; `allow` lets it through with the reason "license unknown or unparseable, not
evaluated". It applies to both modes. With `allow`, a deny-list can be evaded by declaring a license kurra cannot read.
Expect refusals under the default for free-text licenses (PyPI, older RPMs such as `GPLv2+`, npm `BSD`), for packages with no
license, and for releases deps.dev has not indexed yet; a per-package license-scoped exception or `unknown_action: allow`
is the way out.

A source that answers 404 or 410 has no record of the version; any other failure (429, 5xx, a timeout) is a failure to
answer, never "no license". "No record" is remembered for 5 minutes and a failure for 30 seconds, so a lag in deps.dev or an
outage clears quickly; a license that was stated is kept for 24 hours.

Several licenses deps.dev lists for one version are joined with `AND` (it gives no operator, and `AND` never under-reports a
license that applies); a deps.dev `non-standard` entry stays in the expression as a license that cannot be judged. A
Composer `license` list (alternatives, by Composer's own definition) and npm's legacy `licenses` array are joined with `OR`.

| Ecosystem | Where the license is read from |
| --- | --- |
| npm | the registry's version manifest (the publisher's `license` field) |
| PyPI, Cargo, Maven, NuGet, Go | [deps.dev](https://docs.deps.dev/api/v3/), which resolves the license to SPDX. Go has no license metadata: deps.dev detects it from the module's license files. A Go request that names no version (`@latest`, the version list) is not evaluated; each `.info`, `.mod` and `.zip` request is |
| RubyGems | deps.dev: a gemspec's licenses are free text ("Apache 2.0"), which deps.dev normalizes |
| Composer | Packagist's own package document (`p2/<vendor>/<package>.json`), where Composer requires SPDX identifiers; a version's entry inherits the license of the one before it when the document is minified |
| apk | the `license` in the package's own `.PKGINFO`, an SPDX expression |
| RPM | the License tag of the package's header. Fedora states SPDX; older RPMs state free text such as `GPLv2+`, which is not an SPDX expression and so is unknown |
| apt, Docker, Helm, Terraform | not read (see below) |

Every license is what the publisher declares, not something kurra verifies: a package that declares MIT for GPL code
passes any list.

For every ecosystem but apk and RPM the source is the public registry, read anonymously: the answer is cached and shared
by every tenant. A package that exists only on a private upstream has no license there, so it would be unknown. A private
**npm** upstream is therefore not evaluated (the reason "license not evaluated: private upstream"); for the other
ecosystems a package that exists only on a private upstream is unknown and follows `unknown_action`, and a private package
whose name also exists publicly is judged by the public package's license. **Hosted** registries are not evaluated at all:
a hosted file is not a mirror of a public package, so a public registry has nothing true to say about it, and it is allowed
without a reason. A Debian control file has no license field (the license is in `/usr/share/doc/<package>/copyright`, free
text); a container image or a Terraform provider or module has no license of its own to read.

A request that names no single version (a package listing or metadata request, or a PyPI or npm file name kurra cannot
read a version from, such as a legacy PyPI `.egg` or `.exe`) has nothing to evaluate and is never refused by this check. An
unlicensed organization, or a tenant with no policy, never triggers a lookup. A lookup that fails is not returned as an
error to the gateway: it is an unknown license, so a source outage refuses cold packages under the default
`unknown_action` instead of serving them unchecked.

**apk and RPM** are judged from the file itself, so they are judged when the file is first read, by the
[package-facts re-check](#package-facts-re-check): a refused package is not served or kept. The pull before that can only
name the package and is allowed (a package never seen is pending, not unknown). A file that states no license, or one that
is not SPDX, is unknown once it has been read; a file that could not be opened is unknown too, and is refused under the
default (a very large RPM, over 1 GiB, or a full spool, is refused this way). What the file stated, including that it stated
nothing, is remembered **for the tenant** (`license_observations`), so a pull that can only name the package, such as a
cached file, is judged by it, and a license policy tightened after the file was cached still reaches it. A replaced file is
judged by its own license, never its predecessor's. It is per tenant on purpose: what a file states is only as trustworthy
as the mirror it came from, and one tenant's mirror must not set the license another tenant's check sees for the same name
and version. A file that was cached and read while the tenant had no policy (or before this was remembered) has nothing
remembered, so it is allowed by name and judged the next time its file is read (after it is evicted, or the mirror's cache
is rebuilt).

## Package-facts re-check

**What it protects.** Advisories for distro packages are filed against a source package, at a version the file name
omits. A name-only check cannot judge them; the file can. The same goes for the license of an apk or an RPM, which is
written only in the file ([license checking](#license-checking-in-detail)).

- **Where.** [`Gateway.populate`](../../internal/cache/populate.go), once the file has arrived and before it is
  committed to storage. Adapters that can read their own file implement `registry.ContentDescriber` (apt reads the
  `.deb` control file, apk the `.PKGINFO`, rpm the RPM header); [`described`](../../internal/cache/contentverify.go)
  calls it on the spooled copy.
- **What happens.** The blocklist is asked again with the source package, exact version and license the file states. The result
  replaces any verdict the name-only check stored. A refusal aborts the upload and writes no catalog row.
- **If the file cannot be read** the check is made anyway, marked `FactsUnreadable`. The advisory checker allows unless the
  tenant enabled first-pull checking *and* `advisory_fail_closed`, in which case it refuses. The license checker refuses
  an apk or RPM it cannot read unless the tenant's policy sets `unknown_action` to `allow`. Nothing is recorded either way.
- **Not run** on hits (a hit was checked when it was fetched).
- **Client sees** `451`.

## Minimum release age

**What it protects.** A brand-new release is often the malicious one. The policy refuses a version until it has aged.

- **Where.** [`Gateway.checkAge`](../../internal/cache/agegate.go). The [`minage`](../../internal/minage) checker decides; the gateway
  supplies the publish time through the adapter's `ReleaseTimeAdapter`, spending the same backoff, rate limit and
  credential as any upstream read. See [minimum release age](../minimum-release-age/README.md) for the policy itself.
- **When.** Hit and cold fetch. Raising the threshold after caching therefore stops a cached file being
  served.
- **Listings.** The same decision ([`AgeRule`](../../internal/cache/agegate.go)) marks a too-new version in the
  listing of npm and PyPI with the reason, so a resolver that supports it prefers another version. No listing removes
  the version. [Which ecosystems](#listing-markers-by-ecosystem) can be marked is below.
- **Publisher-stated times.** For Go, apk, Helm and Composer the publish time is chosen by the publisher or builder, so the
  checker also records when this registry first saw each version (`minage_release_times.first_seen_at`, written once with the
  database clock) and counts the age from the later of the two. The adapter says which kind it reports with
  `ReleaseTimeAuthority()`; one that says nothing is treated as publisher-stated. The organization setting
  `min_age_first_seen` (`off`, the default, or `enforce`) switches the floor without stopping the recording, and a catalog lookup lets a
  version cached earlier keep that earlier time. Changing a mirror's upstream URL or credential forgets the registry's rows.
- **On error, or with no known publish time while the policy blocks unknown,** refuses (fails secure). That includes a
  first-seen time that cannot be read for a publisher-stated ecosystem.
- **Client sees** `451` with the reason. The refusal records when the version clears the policy, so the entry resolves
  then.
- **Covered ecosystems:** those whose adapters implement `ReleaseTimeAdapter`: npm, PyPI, Maven, NuGet, Cargo,
  RubyGems, Composer, Go, Terraform, classic Helm repositories, apt, Alpine and RPM. Where each publish time comes from,
  and how far to trust it, is in [minimum release age](../minimum-release-age/README.md#where-the-publish-time-comes-from).
  A Composer version whose dist has no `reference` is served through a token download and is not checked.
- **Not covered:** Docker and other OCI images (and charts kept in an OCI registry), whose protocol states no push time,
  and any file that is not a versioned release. The policy neither refuses nor hides anything there.

### Listing markers by ecosystem

#### Governance blocks

A version a manual block (a governance override) refuses is known to the client from the listing, so a range or
"latest" never selects it. A package published to a hosted registry and the mirrors' package of the same name are
blocked apart: an override set with `hosted: true` applies to the hosted package only, and one without it to the
mirrors' package only. The listing reads the manual blocks as it is served (cached for a few seconds and dropped
when an override changes), not after a download was refused, so a block shows at once. A mirror's listing is not
judged by the advisory and license checkers, which would cost an upstream or database lookup per listed version; what
they refuse reaches a listing as the other refusals below do. The console keeps listing the version with the reason, and its
download is refused (451) either way. A blocklist that cannot answer leaves the listing as it is; the download gate still
refuses.

Where the format has a marker the resolver reads, the version is marked; otherwise it is left out. Leaving a version out
has a cost: a client that pins exactly that version sees "not found" (Cargo: "version is yanked") instead of the
reason, which the console shows.

| Ecosystem | Hosted | Mirror |
| --- | --- | --- |
| npm | `deprecated` with the reason; `latest` moves off it | same |
| PyPI | files `yanked` with the reason | same |
| Cargo | `yanked: true` | same |
| Go | left out of `@v/list`; `@latest` answers the newest version not blocked (with every version blocked, the newest, whose download is refused) | left out of `@v/list`; an upstream `@latest` naming it is a 404 |
| Maven | left out of `maven-metadata.xml`; `latest` and `release` move off it | same, and the metadata's `.sha1`/`.md5`/`.sha256`/`.sha512` are those of the served document |
| NuGet | left out of the flat-container `index.json`, which restore resolves from; unlisted and deprecated with the reason in the registration; left out of search | same |
| Terraform | left out of the versions documents | same |
| Composer | left out of the `p2` documents | same (a minified list is served expanded) |
| RubyGems | left out of `info/<gem>`; shown yanked (`-<version>`) in `versions` with the checksum of the served `info` | same |
| Helm | left out of `index.yaml` and of the OCI tag list; a pull by tag, manifest digest or chart digest is refused alike | a block names the whole chart (a version-scoped one is refused when set), and the chart is left out of `index.yaml` |
| apt, Alpine, RPM | left out of the index on its next build; under tenant signing, once the tenant signs | unchanged: the index is the upstream's signed bytes |
| Docker and other OCI images, Homebrew | unchanged (a Docker block names the whole image) | unchanged |

#### Other refusals

A version another gate refuses (one in the blocked-artifact index, or inside the minimum release age) is marked in a
listing only where the format has a marker that carries the reason and that the ecosystem's resolver reads. A marker
without the reason is not used: a client that asks for exactly that version would be turned away without being told
why. "Checked" means the real client was run against the listing, by hand or by the conformance suite
(`min-age-too-new-latest-version`, which fails if the client or the refusal behaves differently).

| Ecosystem | Marker | What the resolver does |
| --- | --- | --- |
| npm | `deprecated`, with the reason | prefers another version for a range |
| PyPI | `yanked`, with the reason | skips the file for a range; prints the reason for an exact pin |
| Cargo | `yanked: true` exists but has no reason, so it is not used | checked (cargo 1.99): a yanked version is skipped for a requirement that allows another, but a `=` pin on it stops at resolution with "version is yanked" and never reaches the download, so the reason is lost. Unmarked, the client picks the version, then the download is refused with the reason |
| NuGet | none: `listed` is in the registration, which restore never reads | checked (dotnet 8.0): picks the version, then the download is refused |
| RubyGems | none: only dropping the version from `info/<gem>` changes resolution; a yank marker in `versions` is ignored | checked (Bundler 2.5): picks the version, then the download is refused |
| Composer | none: a version entry has no marker, and `abandoned` is a warning for the package | checked (Composer 2): picks the version, then the download is refused |
| Go | none: `@v/list` names versions only, and a retraction is a directive in the module's own `go.mod` | checked (go 1.27): picks the version, then the download is refused |
| Maven | none: `maven-metadata.xml` names versions only | checked (Maven 3.10): picks the version, then the download is refused |
| Terraform, Helm, apt, Alpine, RPM | none is used: the listings are the upstream's signed or protocol documents, or a marker would carry no reason | checked (Terraform 1.16, Helm 4.3, apt-get 3.0, apk 3, dnf 5): picks the newest version, then the download is refused with the reason |

Where nothing is marked the failure happens at download, and the client prints what
[the message in a refusal](#the-message-in-a-refusal) describes for its ecosystem. Dropping these versions from a
listing would steer the resolvers too, but is not done for them: a client that asks for exactly that version would see
"not found" instead of the reason.

## Upstream verification (signature and attestation)

**What it protects.** That a file is what the upstream published, and who built it.

There are two layers, and they are independent.

1. **Recording** (`Gateway.Signatures`, present in every build). Each file is judged against what its upstream publishes
   and the result is kept with the cached file. It **does not refuse**: the tenant's policy does, below. The one exception
   is a verdict the verifier calls definitive, which is an integrity failure like a digest mismatch (a `502`, nothing
   stored, whatever the policy): today only the Go checksum database naming another hash for a module's zip or `go.mod`. States: `verified`, `unsigned`, `invalid`,
   `unverifiable`, `not_applicable`. Schemes: a signature over metadata (for example npm's registry signatures), a
   checksum database (the Go checksum database), a signed repository index (apt), or an attestation (for example
   PyPI's). Adapters that judge the file's own bytes read the cold fetch's spool, the one local copy of the file in
   `KURRA_SPOOL_DIR`, limited to `KURRA_SPOOL_MAX_FILE_BYTES` (1 GiB) per file and, across all concurrent fetches, to
   `KURRA_SPOOL_BUDGET_BYTES` (4 GiB). A file over the per-file limit is recorded as unverifiable (or, for a distro
   package whose facts cannot be read, handled by the fail-closed rules), never checked against a partial copy. A
   fetch that finds the budget full is not judged at all: it fails with `503` and `Retry-After`, as a failed attempt
   rather than a verdict, so a moment of disk pressure never becomes a refusal. A cached file judged again on a hit
   is copied to a temp file in the same directory under the same limits; a copy that would pass either one is
   recorded as unverifiable.
2. **Policy** (`Gateway.Signature` and `Gateway.Attestation`, enterprise). Decides from the stored record whether to
   refuse. Because it reads the record, enforcing adds no upstream dependency to a cached pull.

- **Where.** [`verifySignature`, `checkSignature`](../../internal/cache/signaturegate.go),
  [`checkAttestation`](../../internal/cache/attestationgate.go), and [contentverify.go](../../internal/cache/contentverify.go).
- **When.** A cold fetch judges the file after storing it and applies policy to that fresh record. A hit applies policy
  to the stored record. A file with no usable record is verified at the next pull that applies policy, which is a hit,
  and that verification may read the upstream's metadata, signing keys and credential. A `HEAD` of a cached file applies
  both, as the `GET` does.
- **On error** refuses (fails secure). A `Warn` verdict serves the file and logs the reason.
- **Client sees** `451`; the refused file never takes its real name on a cold fetch.
- **Evidence.** Audited, and indexed under gates `signature` and `attestation`.

**Organization trust root.** A Sigstore bundle (npm, PyPI and RubyGems attestations, the cosign signature of a Docker
image or Helm chart) is checked against Sigstore's public instance. An organization that signs with a Sigstore of its
own sets `provenance_trust_root` in its settings, and a mirror then also accepts a bundle that root vouches for: a
bundle verifies if either root vouches for it, so setting one never narrows what the public instance vouches for. A root
that cannot be used is ignored. The root is read when a file is judged, so it applies to a file judged after it is set;
a record kept earlier stands until the file is judged again. A hosted registry is stricter about its own packages: it
checks a bundle against the organization's root alone when one is set.

### Hosted registries

The signature and attestation policies govern **mirrors only**. A hosted registry is the origin of what it serves, so it
checks a file when the file is published, against the keys registered on that registry, and the tenant's policies do not
apply to a pull from it. What each ecosystem's hosted registry checks is the "Hosted registries" table under
[control coverage](#which-ecosystems-each-control-covers).

For a Maven, rpm, apk or Terraform provider file, the result of that check is kept in the same record a mirror's cached
file has, and package detail returns it as `registry_signature` with `enforced_at: "publish"` and no policy fields:
`verified` with the key that vouched for it, `unsigned` (the file carries no signature), `invalid`, or `unverifiable`
(a signature, and no registered key to judge it against). A package published before this was kept reads `not_recorded`.

**With no key registered**, a hosted registry cannot judge a signature, so it stores the file and keeps the signature
`unverifiable` rather than refusing it. Registering a key is what turns checking on, and the `signature_policy: require`
of a Maven or Helm registry is what makes a missing or unverified signature a refusal, so a registry that requires
signatures needs a key first. Two ecosystems differ on purpose:

- **Terraform providers** are refused at upload when no registered key verifies the provider's `SHA256SUMS`. The provider
  registry protocol has a client install a provider only with a signing key and a signed `SHA256SUMS` from the registry,
  so a provider stored unverified could never be installed, and refusing says so where it can be fixed.
- **apk** accepts a package unchecked until the registry's first RSA key is registered. That key turns checking on: from
  then on every upload must carry a signature a registered key verifies, or it is refused with `422`. Registering the
  first key says so in a `warnings` entry of the response.

Why the policies stop there:

- What "verified" means differs. On a mirror a third party's key vouched for the file; on a hosted registry a key
  the tenant itself registered did, so a tenant-wide `require` would measure the tenant against itself.
- What "unsigned" means differs by ecosystem: apt signs a snapshot, not a package; Maven signs a file with a second file;
  Terraform signs a version's checksums.
- A mirror re-verifies a file without a record against its upstream on the next pull. A hosted registry has no upstream
  to re-verify against, so tightening a policy would refuse the tenant's own already-published packages.
- A registry with no key registered judges nothing (see above), so a pull-time gate would measure it against a rule it
  chose itself.

The per-registry settings are the control: the `signature_policy` (`verify`, `require`) of a hosted Maven registry (for
`.asc` files) and of a hosted Helm registry (for a chart's `.prov` file), the `attestations` setting
(`ignore`, `accept`, `require-valid`) and the `attestation_publishers` list (the signers a bundle may come from, matched with
the same patterns as the tenant's list for mirrors) of a hosted PyPI, npm or Maven registry and a hosted rpm, apk or Terraform
provider registry's refusal of a signature that does not verify. An organization-wide floor that also holds hosted registries would be its own feature.

### Verification by ecosystem

What a file is compared with. An ecosystem whose registry publishes nothing to compare a file with is not governed by
the signature policy, and a file the adapter does judge but has nothing to check (a Terraform module) is recorded as
`not_applicable`; both pass the policy untouched.

| Ecosystem | What is checked |
| --- | --- |
| npm | the registry's signature over the version's metadata; Sigstore build provenance |
| PyPI, RubyGems | the attestation published beside the file |
| Go | the Go checksum database |
| NuGet | the repository's signature on the package |
| Maven | the `.asc` beside each file, against keys registered on the mirror |
| apt | the signed `Release` file, the indexes it lists, and the package's SHA-256 in them, against keys registered on the mirror |
| apk | the signature on each package, and the signature on the `APKINDEX` that lists it, against keys registered on the mirror |
| RPM | the signature on each package, and the signature on the `repomd.xml` that lists it, against keys registered on the mirror |
| Terraform | a provider archive's SHA-256 against the version's `SHA256SUMS`, whose detached signature is checked against HashiCorp's pinned key for the `hashicorp` namespace and the key the registry's download metadata names for any other. A module archive: nothing to check |
| Helm (classic) | the chart's `.prov` provenance file, a clear-signed statement of the chart's SHA-256, against keys registered on the mirror. A repository with no `.prov` leaves the chart `unsigned` |
| Docker, Helm (OCI) | the cosign signature, under the build attestation policy |
| Cargo | nothing: crates.io signs nothing. The `cksum` in the sparse index holds the file to a digest (see [integrity](#integrity)) |
| Composer | nothing: Packagist publishes no signature or attestation, and `dist.shasum` is empty for its GitHub archives |

For apk and RPM the repository's signed index counts too. An index that does not match its signature, or a package that
is not the one the verified index lists, makes the package `invalid`. An index that is unsigned, signed by a key the
mirror does not hold, or unreadable, or that does not list the package, leaves the package's own result alone, as most
repositories sign their packages and not their index. A verified `repomd.xml` also vouches for an RPM that carries no
signature of its own, by the SHA-256 or SHA-512 that `primary.xml` lists for it. An `APKINDEX` lists only a SHA-1 of the
package's control segment, so it can count against an apk and never for one.

Terraform's check is also made before a provider archive is stored, whatever the policy says: a provider that does not
match its signed checksums is never cached. For classic Helm the policy decides what a missing provenance file means:
`require` refuses an `unsigned` chart, which is every chart of a repository that publishes no `.prov` (most do not);
`warn` serves it and logs the reason.

## Integrity

**What it protects.** Bytes that are tampered with or truncated in transit never reach a client or the cache.

- **Expected digest.** For adapters that publish digests ([`withExpectedDigest`](../../internal/cache/digestgate.go),
  `registry.DigestAdapter`), the digest is read from the registry's own metadata before the fetch, reusing the copy the
  client's own metadata request left in memory when there is one; otherwise it is a live metadata read. A protocol that
  supplies its own digest (cargo checksums, OCI digests) sets it on the artifact directly. If the metadata read errors,
  the fetch fails (a throttled read is relayed as the upstream's `429`/`503`). If the adapter publishes no digest for
  the file, or the metadata names none, the fetch proceeds without one. A hash that is further from the request than
  one document is looked up by the adapter itself (`registry.DigestLookupAdapter`): NuGet's is in a catalog entry that
  the package's registration pages link to, an RPM's is in `primary.xml` (whose own checksum `repomd.xml` lists), an
  apt package's is in the `Packages` index that the `Release` of a suite the mirror has served lists, and a Maven
  file's is in a `.sha256` file beside it (one more request per cold file). The lookup runs
  with the same credential, rate limit and backoff as the fetch. What it cannot find is no digest (a NuGet feed with no
  catalog, a package no index lists, a hash in an algorithm that is not held, an index that does not match what its
  `Release` or `repomd.xml` lists); a document it cannot read fails the fetch, and an upstream 404 for one is a 502 and
  not a 404 for the file. [Which ecosystems](#digest-by-ecosystem) hold
  their bytes to a digest is below.
- **Hashing.** On a cold fetch SHA-256, SHA-1 and SHA-512 are computed over exactly the bytes written to the spool, in
  the same pass. The hashes are checked once the last byte has arrived and before the file is committed to storage,
  and the upload is aborted on mismatch. SHA-1 is kept only for display next to the others, never for a decision.
- **Truncation.** Nothing is readable under the real name until the commit, which publishes the whole object at once,
  so a truncated entry cannot masquerade as a hit.
- **A changed file is reported.** When the upstream gave no digest to hold the bytes to, the SHA-256 just computed is
  compared with the one the catalog recorded for the same key on an earlier fetch. A difference is logged at error
  level (`an upstream served different bytes for a file it served before`) and counted (`cache.digest_changes`), with
  both digests. It does not refuse: Maven snapshots are mutable by design, so the signal is for an operator, not a
  gate. It sees only a file that was evicted and fetched again; a copy still in the bucket is not re-fetched.
- **A tailed miss** (see [the digest-pinned tail](flows.md#the-digest-pinned-tail)) is checked the same way, once the
  file has arrived: a mismatch commits nothing and cuts every tail short before its last byte, and the client, which
  holds the digest, refuses what it got.
- **Client sees** `502`. Logged as an integrity failure; counted against the upstream's health for OCI mirrors, the
  only ecosystem health is tracked for.

### Digest by ecosystem

The **Digest check** column of the [coverage table](#which-ecosystems-each-control-covers) says which ecosystems hold
their bytes to a digest, and each ecosystem's page says what its upstream publishes. The column counts a digest that
refuses a mismatch before the file is stored, whatever the tenant's policies. Go's zip and `go.mod` are held to the hash
in the Go checksum database in the same way, though that is a hash from an authority beside the upstream and not a
digest the upstream publishes (so the column says partial: a module the database has no hash for, a private upstream
and `.info` are not held). A file that is judged after the fetch (an apk or Terraform provider signature) is covered by
an [upstream verification](#upstream-verification-signature-and-attestation) instead; its failure is recorded, and
refused only where the tenant's policy requires it.

Where no digest holds a file, the [changed-file report](#integrity) above is the only signal.

#### Files no digest holds, and what was decided

These were decided once and are recorded here so the gap is not rediscovered. None is a regression: they were never
held.

| Ecosystem | What the upstream publishes | Decision |
| --- | --- | --- |
| Go | No digest per file. The checksum database records a hash of the whole module zip and of its `go.mod`. | **Held.** A mismatch is refused before the file is stored, whatever the tenant's policy, because for a public module it is definitive. A module the database has no hash for is recorded as unverifiable and cached; a mirror of a private upstream is not checked, so as not to send module names to a third party. |
| apk | A SHA-1 of the package's control segment, which kurra does not use to hold a file. The control segment states the SHA-256 of the data segment, and the package carries an RSA signature over the control segment. | **Not held without keys.** With keys registered on the mirror the package is checked end to end (the signature, then the data segment's SHA-256) and the registry signature policy decides. With none it is recorded as unverifiable and stored: the keys requirement is the gate, so an invalid chain is not refused on its own. |
| Composer | `dist.shasum` is a SHA-1 when set, and empty for the GitHub archives Packagist points at; `dist.reference` is a git commit. | **Not held.** There is nothing to hold a file to, and SHA-1 is not used to hold bytes. |
| Docker, by tag | A tag has no digest of its own. The `Docker-Content-Digest` header arrives with the manifest. | **Not held.** The manifest is checked against that header, which catches corruption in transit but not an upstream that sends a consistent wrong answer. A pull by digest is held. No independent source exists: a tag is only as trustworthy as the registry that serves it, and the options are the existing policies (require a cosign or Notation signature, or pull by digest). |
| Terraform modules | The download answer names an archive location and no checksum or signature. Providers are held to the signed `SHA256SUMS`. | **Not held.** Nothing is published. The changed-file report is the only signal. |
| Helm (classic), chart with no `digest` | `index.yaml` entries may omit `digest`. | **Not held.** The chart is cached and flagged in its detail ("the upstream's index gave no digest for this chart"), and logged once. OCI charts are held like Docker. |

## Upstream protection

**What it protects.** Upstreams from kurra, and kurra's own credentials from misuse.

| Control | Code | Behaviour |
| --- | --- | --- |
| Coalescing | `Gateway.fills` ([fill sessions](../../internal/cache/fill.go)), `metaGroup` ([singleflight](../../internal/cache/singleflight.go)) | One fetch per tenant and artifact, or per metadata document, run on the gateway's own goroutines rather than on the request that started it. Every request shares the outcome, refusals included, and waits on its own context; a file is handed to them only once it is committed: one that gives up returns at once and the fetch carries on, to the end even when nobody waits on it any more, until the server stops it after the shutdown drain (`WithFillStopContext`); the requests still waiting then get `ErrFillStopped`, answered `503` with `Retry-After: 1` and not recorded as an upstream failure. A panic in the fetch releases the key and every waiting request gets an error |
| Cross-replica coalescing | [`FetchLeaser`](../../internal/cache/lease.go), Valkey implementation in `enterprise/fetchlease/valkey` | With Valkey configured, the replicas take a lease per cold artifact (60 s, extended every 20 s while the holder fetches). The holder fetches and, when it releases the lease, publishes how its attempt ended under its own token, in the same step that frees the lease. A waiting replica reads the holder's token when it fails to acquire, then waits for that outcome in Valkey rather than in storage: the release also announces the token on one pub/sub channel each replica subscribes to once (`OutcomeWatcher`), so the waiter is woken by it, and reads the outcome and tries the lease again only every 5 s otherwise, for an announcement that was lost or a holder that died. A lease store that cannot announce is polled about every 250 ms. *Stored* ends the wait; *refused* is returned to the waiter as the same `451` (or `502` for an integrity failure), with the holder's reason, and the waiter makes no upstream request; *failed* (the holder's upstream was unreachable, say) and *busy* (the holder was refused an upstream slot) let the waiter take the lease and try once itself. An outcome belongs to one holder's token, so an earlier refusal is never applied to a later attempt. A holder that dies publishes nothing: its lease expires and a waiter takes over. A waiter waits for as long as the holder keeps its lease and stops once no request waits on it; a lease store that errors is ignored (the replica fetches without it). Without Valkey each replica coalesces only its own requests |
| Stall limits | [`withIdleTimeout`](../../internal/cache/idlereader.go), `ResponseHeaderTimeout` in [transport.go](../../internal/registry/transport.go), [`WithBodyIdleTimeout`](../../internal/registry/idlebody.go), [`watchedPut`](../../internal/cache/putwatch.go), [`partUploader`](../../internal/cache/fillparts.go), `readDeadline` in [storage/s3](../../internal/storage/s3/transport.go) | An upstream has 60 s to begin answering and 60 s between bytes of a body (`WithUpstreamIdleTimeout`), a metadata document's included. A body that sends just enough to avoid that is ended by a floor on its rate (4 KiB/s over the last minute, once 30 s have been spent waiting on it, `WithUpstreamMinRate`) and by an overall cap of 2 h (`WithUpstreamMaxFetchTime`). Only time spent waiting on the upstream counts toward the idle timeout and the floor, so a slow client or storage write is never blamed on it. Any of the three fails the fetch with `ErrUpstreamStalled` (`502`) and stores nothing; a stalled metadata document is served stale when a copy is held. Storage is bounded the same way: a read of a stored object fails with `storage.ErrReadStalled` after `KURRA_STORAGE_READ_IDLE_TIMEOUT` (30 s) waiting on the bucket, and a write (a part of a cold fetch, its commit, or a whole object) is abandoned with `storage.ErrWriteStalled` after `KURRA_STORAGE_WRITE_STALL_TIMEOUT` (2 min) without progress, answered `503` with `Retry-After`. A storage failure, or a client that went away, is not counted against the upstream's health. On Linux every upstream and storage connection sets `TCP_USER_TIMEOUT` (60 s), so a vanished peer is noticed in a minute |
| Backoff | [`checkBackoff`, `observeUpstream`](../../internal/cache/backoff.go) | A `429` or `503` opens a window per credential, or per upstream for anonymous requests, so one tenant finding a throttle protects the others instead of each drawing its own `429`. It honours `Retry-After`, defaults to 5 s doubling per window opened in a row (a burst of throttles while a window is open counts once, and only a longer `Retry-After` extends it), is capped at 5 min *before* up to 20% jitter is added (so the longest window is about 6 min), and the jitter is never subtracted, so `Retry-After` is always honoured |
| In-flight caps | [`acquireUpstreamSlot`, `slotBody`](../../internal/cache/inflight.go), [`fairqueue.Dispatcher`](../../internal/fairqueue/fairqueue.go) | What bounds the load on an upstream: how many calls kurra has open to it at once, per replica. At most 64 calls toward one upstream host from all tenants (`KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST`, `0` to turn it off), in each of the artifact and metadata budgets. A host is known by one key whatever its spelling: lowercased, in punycode, without a trailing dot or `:443`, and with `registry-1.docker.io` and `index.docker.io` as `docker.io` and `registry.yarnpkg.com` as `registry.npmjs.org`; the rate buckets, backoff window and quota use the same key. An adapter has one key, so PyPI's files are counted under its index host. `KURRA_UPSTREAM_HOST_LIMITS` overrides hosts one by one, as a JSON object such as `{"ghcr.io": {"max_inflight": 16, "rps": 50, "burst": 100}}`: `max_inflight` is the host's cap in each budget, `cluster_max_inflight` a cap across the deployment divided between the live replicas where they share a count, rounded up and at least one each (Valkey counts them; without it the cap is per replica), and `rps` with `burst` the host's rate ceiling in each budget, in place of the shared one. A further cap bounds the artifact calls open at once toward every host from every tenant together (`KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL`), because each open fill holds memory: about 512 KiB for a fill held on the spool, and three parts of `KURRA_STORAGE_PART_SIZE_BYTES` (5 MiB) for one a full spool sends to storage from memory (a storage-direct fill, which is still checked before it commits and has nothing to do with the retired `direct` fetch mode; at most `KURRA_FILL_DIRECT_MAX` of those at once, derived as many as take an eighth of the Go memory limit, at least 2, or 16 with no limit). Unset, it is derived from the Go memory limit (see `KURRA_MEMORY_LIMIT_RATIO`): the storage-direct fills, plus as many spooled fills as fit in what they leave of half the limit, between 16 and 1024, or 64 with no limit, so a 512 MiB pod gets 348; `0` turns it off, and the effective values are logged at start. Metadata reads are not counted in it. A cold fetch holds its slot from the request until its body has been read to the end, a read fails, or the body is closed, whichever comes first and only once; any other call holds it until the call returns, and a content verifier's own requests until it returns. Coalesced callers share the one fetch's slot. Artifact fetches and metadata reads have separate slots, so long downloads holding every artifact slot never make a revalidation wait. **Fair queuing** (`KURRA_UPSTREAM_FAIR_QUEUING`, on by default) hands each budget's slots out: a free slot goes to the tenant holding the fewest, then within it to the principal (the user, service principal or token) and the mirror holding the fewest, with recent slot-seconds breaking ties, so tenants' holdings converge to equal shares however long their fetches run. While the deployment has two or more tenants (counted every 10 s, and at once when this replica creates or restores one), a tenant holds at most half of a host and half of the replica, and an eighth of each (at least one) is kept for tenants holding nothing there, so a light tenant's first request starts at once. Queued calls are bounded: twice the host's cap per tenant and host, eight times per tenant, per host and, for the replica's cap, per replica; at a full bound a tenant over its fair share loses its newest call, preferring one nobody waits on, else the arrival is refused. A queued fill whose clients have all gone stands aside while another tenant waits on the host. The queue is shared with the host's state: a `429` or `503` to a call that honours throttling pauses the host for that caller (the credential, or the anonymous egress), refusing what waits and arrives for it with the upstream's own status and the rest of the window, as the backoff window before the slot does, and with Valkey configured the replica tells the others of each window it opens, which hold that caller back there too until the window ends (at most 5 min), keeping a longer window of their own, while only the replica the upstream answered escalates the next one; five failures in a row (connect errors, response-header timeouts, stalled bodies, other `5xx`) open the host's breaker for 30 s, refusing everything there, then let one probe through, doubling the window to 5 min while probes fail; and a `503` or response-header timeout halves the host's cap, at most once per 10 s and never below a sixteenth. Each 10 s spent at the cap without loss doubles it back towards the last cap that ran a period without loss, so a host cut to a sixteenth is whole again in 40 s, and then adds one slot; a loss while it doubles makes the cap it falls to the one that held, which then grows a slot at a time. A `4xx` other than `429` counts as an answer, and kurra's own 2 h cap on a body, a client leaving or a storage failure count as nothing. A metadata check made while serving a cache hit (age, signature) takes a lane of its own, an eighth of the host's metadata cap (at least one, none below a cap of two), beside the metadata queue, so it never waits behind misses, and takes its rate tokens only if they are there now: a full lane or a missing token gives the check's own posture for an answer it could not get, at once. Off, each cap is a first-come line of its own, at most eight calls per slot, with no pause, breaker or adaptive cap in the queue; the backoff window before the slot and the host keys stay. Off also removes tenant isolation entirely: there is no half-a-host ceiling, so one busy tenant can hold every slot of a host and of the replica and a quiet tenant's cold requests wait behind it or are refused. It is an escape hatch, not a setting to run with more than one tenant. A call waits at most `KURRA_UPSTREAM_QUEUE_WAIT` (5 s; `0` refuses at once), and is refused at once when its tenant's measured turn on the host would come later, and then fails with `ErrUpstreamBusy`, `503`, or a package document is served stale. A refusal's `Retry-After` is the queue wait, or the measured turn if longer, at most a minute; the open breaker's is what is left of its window; each is spread up to half as long again once, as the response is written, so clients refused together come back apart. `cache.refused` counts the refusals by reason, `cache.upstream_inflight.queued` the calls waiting, and `cache.upstream_fq.*` what the dispatchers do (waiting, executing, wait, lock wait, host state, starts out of the reserve, ceiling holds, adaptive cuts). What a tenant queues, holds, waits for or is held to (`waiting`, `executing`, `wait`, `reserve_starts`, `ceiling_holds`, `orphan_deferrals`, `slot_held_waiting`, and `cache.refused`) carries `tenant_id`; what a dispatch or a host does carries none. A call takes its credential's rate token before the slot, so no slot is held waiting for it. Its tenant's token and the rate ceiling's it takes before the slot only if they are there at once, and otherwise waits for them once it holds a slot, as it always does for the ceiling of a host with its own `rps`: a tenant's mirrors and principals, and a host's tenants, then get those tokens in the queue's order rather than the order calls arrived in, so one mirror's burst cannot reserve the tokens a sibling mirror would be served first. A call refused a slot gives back every token it took, so a refused call spends no token. Counted per replica even with Valkey: the caps protect the upstream from this replica's open connections and the replica's own memory, and keeping them local costs no round trip per call, so N replicas open up to N times the host cap toward one upstream unless the host has a `cluster_max_inflight`; the rate limit, shared when Valkey is set, is the cluster-wide politeness control. `cache.upstream_inflight.wait` records the wait by ecosystem and kind |
| Rate limit | [`upstreamLimiter`](../../internal/cache/ratelimit.go), `WaitUpstream` | A politeness ceiling on top of the in-flight caps, for calls too short for them to bound (a tenant's 32 slots, half a host, reach 200 starts a second only with calls under 160 ms). Two budgets per tenant and upstream, each a token bucket *and* a shared ceiling per upstream across all tenants (4×): artifact fetches (`KURRA_UPSTREAM_RATE_LIMIT`, `KURRA_UPSTREAM_RATE_BURST`, default 200/s, burst 400) and metadata reads, meaning package documents, indexes, existence probes, digest, publish-time and signing-key lookups (`KURRA_UPSTREAM_METADATA_RATE_LIMIT`, `KURRA_UPSTREAM_METADATA_RATE_BURST`, default 200/s, burst 400). `0` disables a budget. Because the budgets are separate, a burst of revalidations cannot starve cold fetches, and the reverse. It waits for a token rather than rejecting: a waiter reserves the next free slot and sleeps until it, so waiters leave in the order they came, one interval apart, each woken once; one that gives up returns its slot. A bucket idle for 10 minutes and back at a full burst is forgotten, as is a closed backoff window after a further few minutes, so neither table grows with every key ever seen. A tenant waits on its own bucket first, so one tenant cannot make others queue; if the ceiling then refuses, the tenant's token is returned. A credential gets its own budget. Valkey-backed whenever `KURRA_VALKEY_ADDR` is set (not license-gated). A cold fetch waits on a context that survives the client disconnecting, so the wait, for the credential's token before the slot and for the rest once it holds one, is bounded at 30 s each (`WithUpstreamMaxWait`), or the request's own deadline if that is sooner. A request whose turn would come later is refused at once, taking no token: it fails with `ErrUpstreamBusy`, `503` with `Retry-After` set to when its turn would have come, and a package document is served stale when a copy exists. Without the bound a burst of different cold artifacts queues every request, each holding a goroutine for a client that has usually gone |
| Credential rate limit | `credentialBudget` in [ratelimit.go](../../internal/cache/ratelimit.go); `upstream_rate_limit` on an upstream credential | A tenant's own cap on the calls kurra makes with one upstream credential, set on the credential (`credentials:write`): `requests_per_second` (more than 0, at most 10000, fractions allowed) and `burst` (1 to 10000; when left out, the rate rounded up). One token bucket per credential, shared by every mirror that uses it and by their artifact fetches and metadata reads alike, existence probes included. It is taken before the tenant's bucket and the ceiling, which still apply unchanged, so it only ever lowers what kurra sends: a limit above the deployment's changes nothing. When a later bucket refuses, the credential's token is returned too. A refusal is the rate limit's: `ErrUpstreamBusy` (`503`, `Retry-After`) or a stale package document. The limit is read with the credential, which every credentialed call resolves before it waits, through the 10 s credential cache: an edit applies from the next call on the replica that takes it and within 10 s on the others, and a credential that cannot be resolved spends no token. A mirror that fetches anonymously, and a credential without a limit, cost the limiter nothing extra |
| Quota | [`checkQuota`, `callQuota`](../../internal/cache/upstream.go), [`quota.Ledger`](../../internal/quota/ledger.go) | An upstream whose quota is known to be exhausted is not called. Only adapters that report quota headers feed it (OCI today: Docker Hub's `RateLimit-*`). Before the slot a call is only checked; a metered request (an OCI manifest `GET`, signature and referrer manifests included) takes its unit just before it is sent, in one step with the check (one Valkey script across replicas), and gives it back only if it never left. Each answer, `HEAD`s included, sets the count to what the header says is left, less every unit still on its way or taken since. The headers give a window's length but not when it resets, so an answer of none left holds the count at none until a window from that answer; once an anonymous key has been held so for 5 min without an answer, a refused manifest call first reads it again with a `HEAD` of that manifest (no unit), at most once per 5 min per key and replica, and goes if the answer leaves anything. An anonymous key (one budget per upstream for every tenant's anonymous mirrors) is shared fairly: each tenant's units over a trailing 6 h, the share the limit over the tenants active in the last 30 min, and a tenant at its share takes only what no other active tenant is still owed, else `quota_share` in `cache.refused` and `429` with `Retry-After` of when its oldest units age out. A build with the `devquota` tag (`DEVQUOTA=1`) reads `KURRA_DEV_QUOTA_WINDOW`, a shorter window for test runs; a release build never does |
| Credential | [`resolveCredential`](../../internal/cache/upstream.go) | The mirror's credential is attached to the request. Configured but unresolvable, or an unsupported scheme, fails the fetch with `502`. Adapters that follow redirects (apk, maven) drop the credential when a redirect leaves the upstream's origin |
| Stale metadata | [`serveStale`](../../internal/cache/metadata.go) | A last-good package document is served when the upstream is failing, for up to 24 h; never after the upstream says the document is gone |

Failure postures: backoff and quota refuse without contacting the upstream and relay the upstream's `429`/`503` with
`Retry-After`. The in-flight caps wait up to the queue wait for a slot, then report themselves busy. The rate limit waits
up to its bound, and reports itself busy at once when the wait would be longer. The credential fails closed.

**One path to the upstream.** Every request kurra makes to an upstream on a tenant's behalf goes through
[`CallUpstream`](../../internal/cache/upstreamcall.go): the cold fetch in both modes, live metadata, the expected-digest
lookup, the age gate's publish-time lookup, signing-key reads, existence probes, a content verifier's credential, and
the live-proxied npm security, Composer advisory, apt control-file and NuGet search routes. It applies, in order, the
organization tag for the private-network allowlist, the backoff window and known quota (for a `Throttled` call), an
in-flight slot, the credential and the rate limit (the credential's own limit first), then runs the request and records a throttling answer or a success against the backoff
window. `resolveCredential` is unexported, so nothing outside the cache package can attach a credential without it. A
metadata call that is not `Throttled` (the `FetchMetadataLiveStale` path) skips the backoff window and quota but still
takes the rate limit and credential. The two platform jobs in `cmd/kurra` that fetch advisory data for no tenant use
`WaitUpstream` alone, on the metadata budget.

## Outbound address guard

**What it protects.** The server-side request forgery boundary: a tenant chooses an upstream URL, so kurra must not be
steerable at its own network.

- **At configuration time.** Every tenant-configured upstream passes `IsSafeUpstream*`
  ([ssrf_guard.go](../../internal/api/ssrf_guard.go), [netguard](../../internal/netguard/netguard.go)) before it is stored.
  Loopback, link-local, private, unspecified and multicast targets are refused by default. An organization's
  private-network allowlist can except specific prefixes.
- **Cloud control-plane addresses are reachable by no setting.** All of `169.254.0.0/16` (instance metadata, ECS and
  EKS credential endpoints, VPC DNS and time), `168.63.129.16` (Azure WireServer), `100.100.100.200`, `192.0.0.192`,
  `fd00:ec2::/32` and `fd20:ce::254`, in every spelling (IPv4-mapped, translated, NAT64, 6to4, IPv4-compatible,
  trailing dots), plus the metadata host names (`metadata.google.internal`, `metadata.goog`, ...). Neither
  `KURRA_ALLOW_PRIVATE_UPSTREAMS`, an organization allowlist nor a private bucket endpoint can approve one. A host name
  made of numbers alone (`2130706433`, `0x7f.1`, `127.1`) is refused without DNS.
- **At dial time.** The shared upstream client ([transport.go](../../internal/registry/transport.go)) resolves the host
  itself, validates **every** resolved address, then dials the exact validated address. A name re-pointed at an internal
  address after configuration, or resolved differently between a check and a connect, is refused.
- **On every redirect.** A redirect target is revalidated and capped at 10 hops, because following redirects blindly to
  any host is a classic SSRF route. A request that carries a credential keeps its `Authorization` header only to the
  same origin (or an `http` to `https` upgrade of the same host on the default ports); a redirect to a subdomain,
  another port or an `https` to `http` downgrade drops it.
- **A credential is bound to its destinations.** An upstream credential carries `allowed_upstreams`, a list of URL
  prefixes. A mirror can use it only when its `upstream_url` equals one or lies below it on a path-segment boundary;
  create and update of a registry, and the credential verify probe, refuse anything else (422). A prefix is canonical
  (`http` or `https`, no user info, query or fragment; no dot, empty or percent-encoded segments, no `;` path
  parameters), so `…/repo-a/..;/repo-b` is not below `…/repo-a`. Removing destinations needs no secret, adding or
  replacing one needs the secret in the same request, and narrowing is refused (409) while a registry in any state would
  fall outside.
- **The PyPI mirror sends its credential only below the index path.** A file on the index's own host but outside the
  upstream URL's path is fetched without the credential, and only if the index names that origin. A private index that
  serves files outside its own path needs the `upstream_url` set to the common prefix.
- **Limitation: an egress proxy.** The client honours the standard `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`
  variables. When one applies to a request, the dial-time guard validates the proxy's address, not the upstream's, so it
  no longer protects against a name that resolves to an internal address; the proxy resolves and connects. The
  configuration-time check and the redirect check still see hostnames. Behind a proxy, enforce the network boundary at
  the proxy itself. kurra does not set these variables, so a deployment that does not set them is unaffected.
- **Identification.** Requests carry `User-Agent: kurra/<version>` (plain `kurra` in a build with no version) unless an
  adapter sets one; Go's default is rejected outright by some CDNs.

## Storage

**What it protects.** Tenant isolation of the bytes.

- **No shared store.** [`storageFor`](../../internal/cache/storageresolver.go) resolves the tenant's own bucket. A tenant
  with none gets `ErrBucketNotConfigured`, answered `424`. On an ecosystem route the body is plain text ("this tenant has
  no storage configured..."); the `bucket_not_configured` error code belongs to the admin API's JSON envelope. See
  [storage](../storage.md).
- **Tenant-scoped keys.** Every key starts with the tenant, or with the registry's own prefix for a mirror (the
  prefix is derived from the registry, which belongs to one tenant). Removing a registry removes its objects, and two
  mirrors never share an entry, even for the same package name. A copy never crosses tenants. The exact layout is in
  [data-model.md](data-model.md#storage-keys).
- **Redirect only after governance.** A presigned URL is minted by the same `resolveHit` path as a stream, never before.

## Recording and evidence

| What | Where | Notes |
| --- | --- | --- |
| Refusal index | [`recordRefusal`](../../internal/cache/refusals.go) → `blocked_artifacts` | One row per tenant, artifact and gate, with a block count, reasons and references. A refused pull never reaches the catalog, so this is the only record of it. Written for every gate: reputation, blocklist, minimum-age, signature and attestation. Designed not to block the request |
| Catalog | `catalog.Recorder` → `cached_artifacts` | Name, version, checksums, size, access count, source package. Best effort |
| Audit | `audit` events | Minimum-age, signature and attestation refusals are audited as they happen. An advisory verdict *transition* is audited as `advisory.block` / `advisory.allow`, with the actor `system:advisory-first-pull` or `system:advisory-sweep`. Reputation and blocklist refusals are logged and indexed, not audited as events |
| Usage | [`streamFetched`](../../internal/api/gateway.go) | Requests and bytes per tenant and ecosystem; redirected bytes counted separately |
| Upstream health | `recordHealthSuccess` / `recordHealthFailure` | Recorded for OCI mirrors only (the only ecosystem that sets an upstream id on its artifacts). Only genuine upstream trouble counts: kurra's own policy refusals say nothing about the upstream. A cold fetch is recorded once, by one of the requests that waited on it (`cache.HealthReported`) |
| Traces and metrics | `cache.populate`, `cache.check_*`, `cache.fetch_upstream` spans; cache result, fetch duration, rate-limit wait and backoff counters; cold fills by state (`cache.fill.active`), their duration by outcome (`cache.fill.duration`), each request's wait (`cache.fill.wait`) and the requests per fill (`cache.fill.subscribers`); the commit by kind (`cache.commit.duration`); the spool's bytes (`cache.spool.bytes`) and the fills it could not hold (`cache.spool.refused`) | A trace id is returned in the `X-Trace-Id` response header |

## What the client sees

| Status | Meaning | Source |
| --- | --- | --- |
| `401` | Missing, malformed, invalid or revoked token | Front door |
| `403` | Registry scope, permission or IP allowlist; ecosystem disabled; name denied; reputation block | Front door, handler, delivery |
| `404` | Unknown or removed registry. Some ecosystems also relay the upstream's own `404` or `410` for an absent file: Go and Maven clients probe for files that legitimately do not exist | Front door, handler relay list |
| `424` | The tenant has no storage configured | Gateway |
| `429` | Tenant rate limit, or a principal's share of it; too many of the tenant's or principal's requests parked on fills; upstream quota exhausted; the upstream throttled | Front door, gateway |
| `451` | Refused by the blocklist, minimum age, signature policy, attestation policy, or the facts re-check | Gateway |
| `500` | A lookup in the front door itself failed: registry resolution or the IP-allowlist check | Front door |
| `502` | Upstream error, integrity failure, unresolvable credential, a failed denial check or digest lookup. An upstream `404` is a `502` unless the ecosystem's handler relays it (npm tarballs, for one, do not) | Gateway, handler |
| `503` | The upstream throttled with `503`, relayed with `Retry-After`; or kurra's own rate limit toward the upstream stayed saturated past its bound | Gateway |

Ecosystem routes mimic each foreign registry's own wire protocol, so the *body* of an error follows that protocol rather
than kurra's admin error envelope. See [the API guide](../../contributing/api.md).

### The message in a refusal

Every check that refuses a download says why in one sentence that starts "Access is denied:", names the package and
version, the check, and what to do. Only the status and the body shape differ. The shape is the one the ecosystem's
client prints ([`writeRefusal`](../../internal/api/blockmessage.go)): npm's `{"error": …}`, the registry error envelope
for OCI, a `warning` for Composer, an RFC 9457 problem for Maven and PyPI, plain text elsewhere. Whether a client then
shows the body depends on the client; the ecosystem pages say which do.

| Check | Status | Message says |
| --- | --- | --- |
| Governance override, advisory, licence | `451` | blocked by kurra policy, with the advisories (id and severity) and the fixed version when known, or the reasons |
| Minimum release age | `451` | blocked by the minimum release age policy: how old, the age required, when it clears |
| Registry signature, build attestation | `451` | blocked by that policy, with the verification failure |
| A refusal made by another replica | `451` | blocked by kurra policy, with that refusal's reason |
| Name reputation (typosquat) | `403` | blocked by the name reputation check, with the evidence |
| Ecosystem disabled | `403` | the ecosystem is disabled for this tenant by kurra policy |
| Name denial | `403` | reserved by a hosted registry; not served by mirror registries |
| Integrity | `502` | failed the integrity check; nothing was cached |
| Governance check unavailable (fail-closed) | `503` | policy could not be checked; retry (with `Retry-After`) |

## Known gaps and by-design differences

These are not bugs in the diagrams. They are properties of the current implementation worth knowing before relying on a
control.

1. **A tailed miss sends bytes before its fill's checks end.** Only a client that checks the bytes against a digest
   it already holds is tailed, and only for a file nothing reads facts from and no `require` policy covers; a fill
   that does not commit cuts every tail short (see [the digest-pinned tail](flows.md#the-digest-pinned-tail)). The
   retired `direct` fetch mode, which streamed every miss before its checks, is gone.
2. **The blocklist lookup fails open for an artifact with no block on record.** An outage of the governance store
   ungates an artifact this instance has not blocked in the last 24 hours. One it has blocked keeps its last block;
   an earlier allow is not reused. A tenant can choose the other posture for the whole lookup with `governance_fail_closed`, at the price
   of a `503` for everything not yet decided while the governance store is down; the default stays open because that
   outage would otherwise stop a registry whose cached content is still safe to serve. An advisory first-pull lookup
   can also fail closed on its own (`advisory_fail_closed`). Under the default posture a failure of the second check,
   made once a file's own facts have been read, commits the file without that better-informed verdict, and hosted
   Terraform checksum files are not blocklist-checked. The console's artifact detail page returns an error, not a
   stale decision, while the governance store is down and its 30-second entry has expired.
3. **Block decisions are cached for 30 seconds per instance.** Evictions on a verdict or settings change reach every
   instance only when Valkey is configured; otherwise other instances serve their copy until it expires.
4. **A refused first pull of a distro package is downloaded first.** Its source package is only known once the file is
   read, so the first-ever pull of such a package costs an upstream fetch before it is refused. Later pulls stop before
   any fetch.
5. **A `HEAD` of an uncached artifact runs a full cold fetch**, because reading the stream is what fills the cache.
6. **Docker, Helm and Terraform are not checked against advisories.** Advisory blocking covers npm, PyPI, RubyGems,
   Composer, Cargo, Go, Maven, NuGet, apt, apk and RPM, where a package name and version can be matched against an
   advisory. An image is a set of operating-system and language packages inside layers, a chart's risk is the images it
   deploys, and OSV has no Terraform ecosystem, so none of them has that match. They are reported as *not covered*
   (the coverage table, the package detail, `not_available`), never as having no known advisories. kurra already
   generates a CycloneDX SBOM of each cached Docker image and OCI chart (`enterprise/sbom`), but nothing matches it
   against advisory data. The match is planned as a **background evaluation**, not a check on the fetch path: the SBOM
   exists only after the image is cached, and producing a verdict needs the same background processing the advisory
   index already does. When it exists, an image will carry an explicit evaluation state (not evaluated, pending,
   evaluated at a time against a version of the advisory data), the first pull of an image will never be refused by it,
   and "not evaluated" will not read as clean. Until then a tenant who needs this for images should scan them outside
   kurra.
