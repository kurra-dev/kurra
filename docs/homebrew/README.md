# homebrew

Homebrew bottles (prebuilt formula binaries). A bottle is an OCI blob in
`ghcr.io/v2/homebrew/core/<formula>`, listed by a per-version index whose
annotations name the formula, its version and each platform's bottle digest.

A homebrew registry is a **registry** (`internal/registries`) of ecosystem
`homebrew`. It can only be a **mirror**, and only of `https://ghcr.io`: a
Homebrew tap is a git repository, which kurra does not host, and the bottle
identities kurra keeps are shared by every homebrew registry, so they all
read the same upstream. Both are enforced on create and update, and by a
database check.

**Status.** Bottles, bottle indexes and Homebrew's formula metadata are
served. Homebrew's advisories are ingested, and advisory blocking and the
licence policy apply to bottles. The console does not show homebrew
registries yet.

## How bottles are served

brew asks for a formula's index by tag (`manifests/<tag>`) and its bottle by
digest (`blobs/sha256:<hex>`). kurra serves only those two, the `/v2/` probe,
and only from homebrew/core and the legacy portable Ruby repository; any other
path is a 404.

- **Identity.** A bottle is gated, catalogued and stored as its formula and
  version (`openssl@3` 3.6.0_2), not its repository. kurra learns which formula
  a digest belongs to from a deployment-wide map, seeded hourly (and within 5
  minutes of the first homebrew registry) from Homebrew's
  signed formula metadata (verified with the key brew ships) and filled from
  every index a registry fetches. A digest the map does not know yet is a 503
  with `Retry-After` after a short wait; brew retries it.
- **Indexes are kept.** Current brew stops an install when an index request
  fails, so each registry keeps the indexes it was served. While a stored copy
  exists, it is served whenever ghcr.io cannot confirm or replace it, including
  when kurra itself is holding off ghcr.io; only a new index or a 404 changes
  what is served. A stored copy older than 7 days being served is worth an
  alert (see `deploy/README.md`).
- **Portable Ruby.** brew fetches its own Ruby by digest without an index, so
  the seed job reads every portable Ruby index from ghcr.io itself.
- **Not through an OCI mirror.** Every Docker or Helm OCI mirror refuses
  homebrew/core and homebrew/portable-ruby repositories, whatever its upstream,
  so bottles cannot be pulled past these controls.

## Addressing

Path-addressed: a registry is served under `/homebrew/{slug}/`. brew is
pointed at it with environment variables, and brew rewrites bottle URLs from
`https://ghcr.io/v2/...` to `{domain}/v2/...`:

```sh
export HOMEBREW_API_DOMAIN=https://kurra.example.com/homebrew/api
export HOMEBREW_ARTIFACT_DOMAIN=https://kurra.example.com/homebrew/corp
export HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1   # required: without it brew sends the token to ghcr.io
export HOMEBREW_DOCKER_REGISTRY_TOKEN=kurra_xxxxxxxx
```

The slug `api` is reserved for the formula metadata route.

**A netrc file instead of the token variable** keeps the token out of the
environment: point `HOMEBREW_CURLRC` at a curl config that names the netrc file,
and leave both token variables unset. brew then sends no `Authorization` of its
own and curl sends the netrc entry (any login, the token as the password).
Setting `HOMEBREW_DOCKER_REGISTRY_BASIC_AUTH_TOKEN` to anything, even `none`,
sends that value instead, which kurra refuses.

```sh
printf 'machine kurra.example.com\n  login token\n  password kurra_xxxxxxxx\n' > ~/.netrc && chmod 600 ~/.netrc
printf 'netrc-file = %s/.netrc\n' "$HOME" > ~/.curlrc-kurra
export HOMEBREW_CURLRC=$HOME/.curlrc-kurra
unset HOMEBREW_DOCKER_REGISTRY_TOKEN HOMEBREW_DOCKER_REGISTRY_BASIC_AUTH_TOKEN
```

## Formula metadata

`/homebrew/api/` serves Homebrew's signed metadata files, the ones brew reads
from `HOMEBREW_API_DOMAIN`, without authentication: brew fetches them before
it sends any credential, and they are public and signed. It is per deployment,
not per registry, and on by default (`KURRA_HOMEBREW_METADATA_ENABLED`).

- **Files:** only the signed ones brew 4.4 and later read:
  `internal/packages.<tag>.jws.json` (brew 6), `internal/formula.<tag>` and
  `internal/cask.<tag>` (brew 4.6 to 5.1), `formula.jws.json`, `cask.jws.json`
  and the tap migrations. A tagged file is served only for a platform the
  bottle map knows, so a fresh deployment answers them once its seed job has
  run. Anything else is a 404 without asking formulae.brew.sh.
- **Verification:** each replica fetches a file when asked, and serves it only
  once its signature verifies with the key brew ships.
- **Never older:** a replica never serves an older generation than it holds,
  nor one older than the generation the seed job last published: a packages
  file is ordered by the generation time in its signed payload, any other by
  its Last-Modified. When formulae.brew.sh answers with an error or an older
  or unverifiable file, the copy held is served.
- **Validators:** kurra's own, the file's digest, so a client sees the same
  ETag whichever of formulae.brew.sh's servers kurra fetched from. Conditional
  requests, gzip and ranges are answered.
- **Limits:** per client address (an IPv6 /64), and a disk budget per replica.
  Behind an ingress, set the trusted proxies, or every client shares one
  address.
- **brew's own fallback:** brew falls back to formulae.brew.sh when kurra does
  not answer a metadata file, and that cannot be turned off. Only bottle
  requests are governed; metadata only tells brew what exists.
- **Files are fetched before they are asked for.** brew gives up on a
  download that sends under 100 bytes a second for 5 seconds, and
  formulae.brew.sh can take longer than that, so a replica's first fetch of a
  file would send brew to formulae.brew.sh (and fail a client that cannot
  reach it). Once a homebrew registry exists, each replica fetches, at start
  and then hourly, the files it does not hold: those of every platform
  (`formula.jws.json`, `cask.jws.json` and the tap migrations, about 10 MB
  compressed) and the platform-tagged files any replica was asked for in the
  last 30 days (16 at most, a few MB each). They count against the disk
  budget. A platform no client asked for yet is still fetched on its first
  request. Once a copy is held, a slow formulae.brew.sh delays no one: a
  request waits 2 seconds at most and is answered from the copy held.

## Advisories

Homebrew publishes OSV records for its formulae itself
(`https://formulae.brew.sh/api/advisories.json`); osv.dev does not carry
them. kurra reads that feed hourly, with the rest of OSV sync
(`KURRA_OSV_SYNC_ENABLED`), and only while a homebrew registry exists. The
records are then matched against cached bottles like any other OSV data,
and advisory blocking refuses a bottle by its formula and version, as it
does a package of any other ecosystem.

- **Ids.** A record's id is Homebrew's own (`BREW-<formula>-…`). The CVE and
  GHSA ids it derives from are its `upstream` ids, which kurra uses for EPSS
  and KEV and to link the record on osv.dev.
- **Versions.** Ranges are in brew's own versions, including the revision
  (`1.14.1_2`), so a revision that carries a backported fix is not flagged.
- **Coverage is Homebrew's.** The feed covers the formulae Homebrew has
  matched to upstream advisories, including findings against the resources a
  formula bundles. A formula without records has no known advisories, which
  does not mean it has none.
- **Removals.** A record that leaves the feed is withdrawn, but only from a
  complete feed whose record count matches its `meta.count`, and no more
  than a tenth of the records held (or 50) at once; a feed that would drop
  more is refused and logged.
- **Trust.** The feed is unsigned and fetched over HTTPS. A record is
  accepted only for the formula it is filed under, so the feed cannot add
  advisories for another formula or ecosystem.

## Licences

A bottle's licence is the SPDX expression its formula names, from Homebrew's
signed metadata or the bottle index, and the licence policy judges it like
any other package's. Homebrew writes two licences of its own as LicenseRefs:
`LicenseRef-Homebrew-public-domain` and
`LicenseRef-Homebrew-cannot-represent`. An allow-list must name them to
allow them, and a deny-list treats them as unknown. A formula that names no
licence (some old bottles' indexes) has an unknown licence, which follows the
policy's `unknown_action`.

## SBOM

Enterprise. A bottle carries the SPDX SBOM Homebrew wrote while bottling it,
at `<formula>/<version>/sbom.spdx.json` in the bottle's tarball. When a bottle
is cached, kurra reads that file out of it in the background and keeps it
alongside the bottle, one document per bottle (so per platform). It is shown on
the package's page and served by the SBOM API (`/api/v1/tenants/{tenant_id}/sbom`,
`ecosystem=homebrew`, the formula as `name` and the bottle's digest as `digest`),
like the SBOM kurra generates for a Docker image or Helm chart.

- **As Homebrew wrote it.** The document is the bottle's own file, unchanged:
  kurra does not generate one, and does not merge in the
  `sh.brew.sbom.supplement` annotation of the bottle index.
- **No SBOM.** A bottle without the file, or whose file is over 4 MiB or is not
  an SPDX JSON document, is reported as having no SBOM (status `absent`). The
  pull itself is never affected: the file is read after the bottle is cached.
- **Settings.** The `sbom` feature and the `sbom_enabled` setting apply as they
  do to generated SBOMs.

## Sizing

A brew install is bursty, and every request counts against the tenant's
inbound limits (`KURRA_TENANT_RATE_LIMIT`, `KURRA_TENANT_RATE_BURST`,
`KURRA_TENANT_CONCURRENCY_LIMIT`, by default 100 a second, a burst of 200 and
20 in flight; see [the controls](../gateway/controls.md)).

- **Per formula:** one bottle index and one bottle. A dependency tree can be
  large, Linux's especially: jq is 14 formulae, ffmpeg 67.
- **In parallel:** current brew fetches up to twice the machine's core count
  at once.
- **An index** costs one round trip to ghcr.io (about 0.4 to 0.8 s) unless the
  replica confirmed it in the last 30 seconds.
- **A bottle whose digest kurra does not know yet** waits up to 2 seconds for
  its index, holding its slot, before a 503 that brew retries.

One machine installing fits the defaults. Machines installing at the same time
(a CI fleet) each take up to twice their cores in slots: raise the tenant's
concurrency limit (`rate_limit_concurrency`) to roughly the machines installing
at once times twice their cores, and the burst to two requests per formula of
the largest tree. A refusal is a 429 with `Retry-After`, which brew's curl
retries. These figures come from single-machine runs; installs at fleet scale,
and ghcr.io's own limits on anonymous index requests, are not measured.

## Permissions

`homebrew:pull`, held by the system roles that hold the other pull
permissions. There is no `homebrew:publish` or `homebrew:delete`: nothing is
published to a homebrew registry. Cached bottles go with the registry when it
is purged.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | — Not offered |  | Only homebrew/core formulae are served, and Homebrew reviews each before it is merged, so a name close to a popular one is a real formula, not an imitation. |
| Minimum release age | ✕ Gap |  | Not used. Homebrew's metadata points every up-to-date client at the latest version only, so holding a new version back would leave nothing to install. |
| Advisory blocking | ● Covered |  | Homebrew's own advisory feed, matched against the bottle's formula and version; findings against a formula's bundled resources included. |
| License policy | ● Covered |  | The SPDX expression the formula's signed metadata or bottle index names. A formula that names none has an unknown license, which follows the policy's unknown_action (refused by default). |
| Registry signature | — Not offered |  | homebrew/core publishes no registry signature. |
| Build attestation | ✕ Gap |  | Not checked by kurra. Each bottle has a GitHub build attestation, which brew verifies itself with HOMEBREW_VERIFY_ATTESTATIONS=1, including for bottles served through kurra. |
| Digest check | ● Covered |  | The SHA-256 each bottle is named by, and the digest ghcr.io gives each bottle index. |

### Hosted registry

kurra has no hosted homebrew registries: homebrew registries can only be mirrors.

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
