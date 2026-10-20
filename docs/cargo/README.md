# Cargo

Cargo is served per registry. A tenant has any number of Cargo registries,
each with a slug, and every Cargo URL is `/cargo/<slug>/...`: point the
client at `sparse+https://<kurra>/cargo/<slug>/` (the sparse registry
protocol, [Cargo's registry
index](https://doc.rust-lang.org/cargo/reference/registry-index.html)). A
registry is either a **mirror**, a pull-through cache in front of the sparse
index its upstream URL names, or **hosted**, where the tenant publishes its
own crates and kurra is the origin. Every tenant starts with a mirror of
crates.io whose slug is `crates-io`. An unknown
or removed slug is a 404, and the slug is only looked up among the calling
token's own tenant's registries. Errors are in Cargo's JSON shape
(`{"errors":[{"detail":"..."}]}`), which `cargo` prints.

A hosted registry only ever serves what was published to it: a miss is a 404
and never a fetch from `index.crates.io`, so a dependency-confusion attempt
cannot be answered by the public index. Publishing, yank and unyank on a
mirror are refused (405, or 403 for a token without the permission the request
needs: `cargo:publish`, or `cargo:delete` for a yank or unyank). The same crate
name in two hosted registries (even of one tenant) is two independent crates. `api.CargoHosted` is an interface
only because `internal/cargohosted` imports `internal/api`.

`internal/registry/cargo` fetches mirror files; `internal/api/cargo.go` owns
routing (`/cargo/:slug/...` behind the Cargo auth middleware and
`api.ResolveRegistry`, one wildcard route per method, because gin won't let
a catch-all share a parent with static siblings and cargo needs three shapes
under the registry) and the mirror protocol. `internal/cargohosted` owns
everything hosted-registry-specific: the index and download routes for the
registry's own crates, `cargo publish`, yank, unyank and the owners
endpoints. Hosted crates are stored by `internal/cargopackage`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Mirror registries

A mirror works from its own registry row: the `upstream_url` is the base URL
of the upstream's sparse index (a leading `sparse+` and a trailing slash are
ignored; the seeded mirror's is `https://index.crates.io`) and the optional
`upstream_credential_id` names the shared upstream credential it fetches
with. Nothing is read from a per-ecosystem setting, so two mirrors of one
tenant with different upstreams and credentials are independent: each has
its own cache entries, its own rate-limit and back-off bucket (keyed by the
upstream's host) and its own stored crates.

`GET /cargo/<slug>/config.json` fetches the upstream's `config.json` through
the same gateway path as an index file (credentialed, rate limited,
coalesced, conditional, and served stale when the upstream is down) and
rewrites it: `dl` and `api` always point at the registry's own URL
(`<base URL>/cargo/<slug>/api/v1/crates` and `<base URL>/cargo/<slug>`; the
base URL is the configured `KURRA_BASE_URL`, never the request's `Host`
header) and `auth-required` is forced to `true` (see [auth.md](auth.md)).
Cargo sends its token to whatever host `api` names, so it is never left
pointing at the upstream. A document that cannot be read or rewritten is a
502, never the upstream's own.

A per-crate sparse-index file (e.g. `GET /cargo/<slug>/li/bc/libc`) is
live-proxied from the upstream's index and treated as mutable. The response
carries an `ETag` computed from its bytes and `Cache-Control: private,
no-cache`, so the `If-None-Match` cargo sends to revalidate its cached copy is
answered `304` (the upstream is still asked on each request). When the
upstream is unreachable or throttling, the last good copy is served with
`Warning: 110`, `Age` and `X-Kurra-Stale: true`. A missing crate (404, 410)
is relayed as it is; a 401 or 403 from the upstream is a 502, so cargo does
not conclude that its own token is bad.

`GET /cargo/<slug>/api/v1/crates/{crate}/{version}/download` is cache-through.
A not-yet-cached crate is fetched from the location the upstream's
`config.json` announces in `dl`, honouring its markers (`{crate}`,
`{version}`, `{prefix}`, `{lowerprefix}`, `{sha256-checksum}`; without any,
`/{crate}/{version}/download` is appended). Its sha256 must equal the index
line's `cksum` before it is stored or served; a mismatch is a 502 with
nothing cached. The crate is stored under the registry's own storage prefix,
so removing the registry removes its cache. The registry's credential is sent
as a raw `Authorization` header to the index host, and to the download host
only when that is the same origin; a CDN named by the upstream never sees it.
The upstream's download host is reached through the same dial-time address
check (and the organisation's private-network allowlist) as the index.

Crate names and versions from a request are checked before they are put into
a URL or a storage key (names: ASCII letters, digits, `-`, `_`; versions:
semantic-version characters), and a request that fails the check is a 404.

`GET /cargo/<slug>/api/v1/crates?q=` (`cargo search`) answers an empty result
(`{"crates":[],"meta":{"total":0}}`): kurra does not proxy the upstream's
search. A mirror answers `HEAD` with 405 rather than fetching the object.

### Reserved names

Before any cache or upstream access, a mirror asks whether the tenant's
hosted registries reserve the crate name or have ever published it. `-` and
`_` and case are folded for the comparison, so cargo's probe of the
alternate spelling is caught. A reserved name is a 403 with a plain-text
reason on index and download requests, also when a copy is cached or a stale
index file exists; the reason does not say which registry or tenant holds the
name. Cargo treats a 403 on an index file as a hard error and prints the body,
so a build that depends on a reserved name stops with that message instead of
falling back to another source. A failed lookup is a 502. `config.json` names
no crate and is not affected. Note that a hosted crate's dependency declared
with the crates.io index URL as its `registry` is fetched by consumers
directly from crates.io unless their `[source.crates-io]` is replaced with a
kurra mirror, in which case this check applies.

## Hosted registries

Creating a hosted registry, and publishing to one, needs the hosted-registry
license (`entitlement.FeatureHostedRegistry`), checked per publish: an
unlicensed organization's `cargo publish` is answered `403` in Cargo's JSON
error shape. Reading, yank, unyank and the owners endpoints are never
license-gated, so a lapsed organization keeps serving and can still yank a
bad version.

`config.json` is generated: `dl` and `api` under the registry's own URL and
`auth-required: true`. The sparse index of a crate is built from the stored
version rows on every read, at the crate's own lowercase path (`li/bc/libc`
layout), as on crates.io: one NDJSON line per version, oldest first, naming
the crate as it was first published. A version an administrator removed (or
purged) keeps its line with `yanked` set, see [Removal, restore and
purge](#removal-restore-and-purge). Each dependency's publish-payload
`version_req` key becomes the index format's `req`, and a renamed dependency
(`package = "..."` in `Cargo.toml`) has its `name` and `package` swapped to
the index's convention: `name` is the name in `Cargo.toml`, `package` the real
crate. `cksum` is always the sha256 of the stored `.crate`; a `cksum` in the
publish metadata is dropped. A crate with no published version at all, or
only a pending one, is 404; a crate whose versions were all removed still
answers 200, every line yanked.

Crate names follow crates.io: ASCII letters, digits, `-` and `_`, a letter
first, at most 64 characters, and not a reserved word (Rust keywords, the
standard crates `std`, `core`, `alloc`, `proc_macro` and `test`, and the
Windows device names such as `nul` and `com1`). `-` and `_` are the same
character and case is folded when comparing names, so `Foo_Bar` and `foo-bar`
are one crate, which is named in the index by the spelling of its first
publish; downloads and publishes accept any spelling. Versions must be
semantic versions, and two spellings that differ only in build metadata
(`1.0.0+a`, `1.0.0+b`) are one version.

Each index line follows the [index JSON
schema](https://doc.rust-lang.org/cargo/reference/registry-index.html#json-schema):
`v` is 1, or 2 when the crate has features using the `dep:` or `?/` syntax,
which then sit in `features2` (and the rest in `features`) so cargo older than
1.60 skips the entry instead of misreading it. `pubtime` is the RFC 3339 time
the version was published; it is not changed by yank or unyank. `rust_version`
is carried when the crate declares one.

The index file has an `ETag` (derived from the crate's revision, which every
publish, every yank or unyank that changes a flag, and every removal and
restore increments, so a yank of an already-yanked version changes nothing), a `Last-Modified`, and
`Cache-Control: private, no-cache`. A request whose `If-None-Match` or
`If-Modified-Since` still matches is answered `304` after reading only the
crate row, which is what cargo does to revalidate its cache. A crate that
does not exist has no validators.

### Publish

`PUT /cargo/<slug>/api/v1/crates/new`, the body framed as `<u32 LE metadata
length><metadata JSON><u32 LE .crate length><.crate bytes>`. Both lengths are
checked against their limit (8 MiB for the metadata, `KURRA_CARGO_MAX_PUBLISH_BYTES`
for the crate, 10 MiB by default as on crates.io) and against the bytes the
request says it has before anything is read, so a forged prefix allocates
nothing; the crate is streamed to a temporary file while its digests are
computed, and anything after the crate frame is refused. The metadata is
validated: name, version, and the shape of `deps` (each needs a `name` and a
`version_req`) and `features`.

Order of a publish: a short transaction creates the crate row if needed and
inserts the version as a *pending* claim (the unique key on the canonical
version is the claim, and a permanent tombstone left by an earlier removal is
checked here); then the `.crate` is written, with no transaction or lock held,
to a content-addressed key under the registry's storage prefix,
`<registry-id>/cargo/blobs/sha256/<sha256>`; then a second short transaction
turns the claim ready. A write that fails deletes the claim, and the crate row
when it has no other version, so the same version publishes again once
storage recovers. A crash between the steps leaves a pending row, which reads
never see.

Responses, all in Cargo's error shape: `200` with `{"warnings": {...}}`; `400`
for an invalid payload, name or version; `403` when not licensed, the token
lacks `cargo:publish`, or the registry is in strict mode and no reservation
covers the name; `404` for an unknown registry; `405` on a mirror; `409`
when the version (or another spelling of it) is already published
("crate version 1.0.0 is already uploaded"), when another publish of it is in
progress (with `Retry-After`), when it was removed earlier and can never be
published again, or when a mirror of the tenant already serves the crate and no
override exists (see [Namespace and trust](#namespace-and-trust)); `413` over
the size limit; `424` when the tenant has no
storage bucket configured. A real `cargo publish` pre-checks the index and
never sends a duplicate itself, so the `409` is for other clients and races.

### Download

`GET /cargo/<slug>/api/v1/crates/{crate}/{version}/download` serves a ready
version's bytes with its `Content-Length`, a strong `ETag` (the sha256, equal
to the index `cksum`), `Last-Modified` and `Accept-Ranges: bytes`. A matching
`If-None-Match` is a `304`, `HEAD` answers the headers, and a `Range` request
is answered `206` (served from a temporary copy, since storage streams whole
objects). A yanked version stays downloadable (that is what yanking means). A
miss is a 404; a version an administrator removed is a 404 too, with the
message "crate version `1.0.0` was removed by an administrator", which cargo
prints. A storage failure is a 502 or 424, never a 404 that looks like a
removal. Downloads are metered as hosted reads through the governance seam;
a HEAD or a 304 serves no bytes and is not counted.

### Yank, unyank, owners, search

`DELETE .../{crate}/{version}/yank` and `PUT .../{crate}/{version}/unyank` flip
the version's `yanked` flag, shown in the index line. The version stays
downloadable and listed, nothing is removed or purged, and it is reversible at
any time; cargo's resolver skips a yanked version for new resolutions and
still builds a lockfile that pins it. Both need `cargo:delete`, which
`cargo:publish` does not imply (a publisher can publish but not yank), are not
license-gated, and answer `{"ok":true}` (also when the flag already had that
value; the audit line says `changed=false`). An unknown crate or version is a
404 with the message "no such published version"; a version an administrator
removed is a 404 with "removed by an administrator", since a flag on content
that is gone would be a misleading success. Yank is never a removal.

`cargo owner --list` reports the tenant as the sole owner of a crate the
registry has (404 otherwise). `cargo owner --add`/`--remove` answer 501 and
change nothing: who may publish is managed with kurra's roles, not per crate.
`cargo search` against a hosted registry answers 501 ("search is not
supported by hosted registries"); cargo prints the message.

### Removal, restore and purge

Cargo's protocol has no removal: `cargo yank` only flags a version. Removing
content is therefore an admin API operation, under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name}`,
the crate name in any spelling Cargo equates and the version in any spelling
of the release (`1.0.0+a` and `1.0.0+b` are one). None of them is
license-gated, so a lapsed organization can still remove, restore and purge.

| Call | Permission | Effect |
| --- | --- | --- |
| `DELETE .../{name}/{version}` | `cargo:delete` | Removes one published version. |
| `DELETE .../{name}` | `cargo:delete` | Removes every published version of the crate. |
| `POST .../{name}/{version}/restore` | `registries:admin` | Restores a removed version. |
| `POST .../{name}/{version}/purge`, `POST .../{name}/purge` | `registries:hard_delete` | Deletes the content of removed versions for good. |

A removal is a soft delete. The version row turns `removed` (`removed_at`,
`removed_by`) in one transaction with a permanent `removed` tombstone on the
canonical crate name and version and the crate's revision bump, so the
version is gone at once: its download answers 404 (never reaching a mirror),
`cargo yank` and `cargo yank --undo` refuse it, and the same version can
never be published again, in any spelling of the name or the version (`409`).
Its line stays in the sparse index with `yanked` set, so resolvers stop
selecting it while a lockfile that pins it learns, from the 404's message, why
the download failed. The content stays in storage until it is purged. Removing
a crate removes its published versions and keeps the crate row, so the name
stays the registry's and new versions publish at once.

A build whose `CARGO_HOME` already holds the crate is not affected: cargo
builds a locked dependency it has downloaded without asking the registry
again. Only a clean cache sees the removal.

Restore needs the version removed no longer ago than the registry's
`retention_days` (30 by default). It sets the version back to `ready`, clears
the `removed` tombstone and bumps the revision; the index line shows the
author's own yank flag again, because yank is independent of removal. After
retention, after a purge, or for a version that is not removed, restore is a
`409`.

Purge marks removed versions `purged`, keeps a permanent `purged` tombstone
and deletes the `.crate` objects that no other version row of the registry
references: versions with identical bytes share one object, which survives
until the last of them is purged. The index line stays, yanked. The delete
runs under a registry-wide lock that a publish's claim also takes, so a
publish never claims content that is being deleted. It is repeatable: a purge
whose delete failed leaves the rows purged, and calling it again repeats the
delete. A version must be removed first (`409` for a published one; purging a
crate with a published version is a `409` too), and a purge also works on a
removed registry.

Purging a registry deletes its crate and version rows together with the rest
of its content; the tombstones stay.

The ever-hosted release check asks whether every version of a name is
purged, across the tenant's hosted Cargo registries.

### Namespace and trust

Cargo has no namespaces, so a hosted registry reserves exact crate names (or
globs such as `acme-*`) instead. `-` and `_` are one character and case is
folded, so a reservation of `Foo_Bar` covers `foo-bar`, `FOO_BAR` and every
other spelling. Organization-wide reservations are unique across the
organisation: no two hosted registries of one organisation may reserve
overlapping names (a tenant admin's reservation binds only its own tenant). They are managed
with the shared reservation routes (see [api.md](api.md#namespace-admin-api)).

**Strict mode.** It is on by default for a hosted registry: a publish whose
crate name no reservation of the registry covers is refused with `403`, and
turning it off (`PATCH` the registry with `"strict_mode": false`, which needs
the license) admits every name. The check runs after the whole publish body
has been read, so cargo is still listening when the answer arrives. Cargo
prints the registry's message:

```
error: failed to publish kurra-ns-demo v0.1.0 to registry at http://127.0.0.1:62308/cargo/main

Caused by:
  the remote server responded with an error (status 403 Forbidden): no reservation of this registry covers the crate "kurra-ns-demo", and the registry is in strict mode: a user with the registries:admin permission must reserve the name on the registry, or turn strict mode off. Nothing was published.
```

**The ever-hosted record.** Once a version is stored, the crate's name is
written to the tenant's ever-hosted record, and the tenant's Cargo mirrors
answer `403` for that name from then on: its index file and its downloads,
copies cached earlier included (see [Reserved names](#reserved-names)). The
record is written after the version is ready, not as part of its claim: it is
another store, and a failed publish must not leave a name behind. Recording is
idempotent and is tried three times; if it still fails the publish stands (the
crate is already served) and `ever_hosted.record_failed` is audited, and the
next publish of the name, a refused duplicate included, records it. The same
name in two hosted registries of a tenant is held once, against the registry
that published it first.

**The public-name guardrail.** Publishing, or reserving, a name that a mirror
already serves would make every mirror of the tenant refuse that public crate,
which is rarely intended. So before the first publish of a name that is not
yet in the ever-hosted record, and before an exact-name reservation, kurra
asks the sparse index of every Cargo mirror of the tenant for the crate's
index file (`GET <index>/<prefix>/<name>`, for example `se/rd/serde`) with the
mirror's own credential, through the same SSRF-guarded client, per-upstream
rate limit and backoff as a mirror fetch, with a 5 second limit and a bounded
read. An index lists a crate in the spelling it was published with and `-` and
`_` are the same character, so each spelling is asked for (every combination
for up to three separators, otherwise the all-hyphen and the all-underscore
one). Mirrors that share an upstream and a credential are asked once.

- The index file exists (`200`): the publish is refused with `409`, naming the
  mirror and the override needed:

  ```
  Caused by:
    the remote server responded with an error (status 409 Conflict): the name "kurra-ns-demo" is already public: the mirror crates serves it, and a hosted registry would make every mirror of this tenant refuse it; a user with the registries:admin permission must record a shadow_public_override for the name first. Nothing was published.
  ```

- `404`, `410` or `451` from every upstream: the name is not public and the
  publish goes ahead.
- An upstream that cannot answer (an error, a timeout, a throttling window,
  any other status): kurra's own records of the mirror decide, which are an
  index file it fetched earlier (held in memory) or a `.crate` it cached. A
  record refuses like a found name (the message says the cache holds a
  record); with no record the publish **fails open**, goes ahead and audits
  `guardrail.probe_unavailable`.
- A glob reservation is not probed, since there is no exact name to ask for;
  it only warns (`guardrail.public_prefix`) that the mirrors will refuse
  everything it covers.

A user with `registries:admin` accepts the shadowing with
`PUT /api/v1/tenants/{tenant_id}/shadow-overrides` (or
`"shadow_public_override": true` on the exact-name reservation): it records who
and when, is audited, is per tenant and name, and a name with an override is
not probed. Once such a crate is published the mirrors refuse the public one.

**Releasing a name.** `DELETE .../ever-hosted?ecosystem=cargo&name=<crate>`
removes a name from the record so the mirrors may serve the public crate again,
when every version of it is purged in every hosted registry of the tenant (or
with `confirm=true`). It is audited and works under a lapsed license. A
reservation that still covers the name keeps the mirrors refusing it.

**Dependencies.** A publish whose dependencies are taken from crates.io (the
`registry` field cargo writes for them is the crates.io index URL) is checked
against the same deny list: a dependency whose name a hosted registry of the
organisation reserves or has hosted is reported in `warnings.other` of the
response, which cargo prints as a warning, because a build that resolves it
through the tenant's crates.io mirror would be refused. The publish itself is
not affected.

**License lapse.** A lapsed hosted-registry license blocks publishing, adding
a reservation, changing strict mode and recording an override. Removal,
restore, purge, yank and unyank, releasing a name and removing an override keep
working, and reading is never gated.

What cargo prints when a build asks the tenant's mirror for a name the tenant
hosts (the mirror's `403` carries the reason):

```
error: failed to get `kurra-ns-demo` as a dependency of package `consumer v0.1.0`

Caused by:
  failed to load source for dependency `kurra-ns-demo`

Caused by:
  unable to update registry `kurra`

Caused by:
  failed to get successful HTTP response from `http://127.0.0.1:62590/cargo/crates-io/ku/rr/kurra-ns-demo` (127.0.0.1), got 403
  body:
  crate "kurra-ns-demo" is reserved by a hosted registry and is not served by mirror registries
```

### Pending claims

A publish that dies between its claim and its finish leaves a `pending`
version row that answers `409` with `Retry-After` for that version. A periodic
job (`internal/cargopackage/reaper`, a River job, no entitlement check)
deletes pending rows older than `KURRA_CARGO_PENDING_GRACE` (default 15m)
every `KURRA_CARGO_REAPER_INTERVAL` (default 5m), with the crate row when
nothing else is in it and the objects only the claim used (never one a ready,
removed or purged row still references). It never touches `ready`, `removed`
or `purged` rows. A publish that finishes after its claim was reaped answers
`409` ("took too long") and publishes nothing. Each reap is audited
(`hosted.pending_reaped`).

### Audit and metering

Every write goes through the governance seam: a publish, a yank, an unyank
and every refused attempt (missing `cargo:publish` or `cargo:delete`, no license, invalid name
or payload, duplicate version, unknown version, owner change) is recorded with
the registry, crate, version, actor and outcome. Removal, restore and purge
are recorded as `hosted.delete` (with `via=admin`), `hosted.restore` and
`hosted.purge`.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how crate
bytes reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of `/cargo/<slug>/api/v1/crates/{crate}/{version}/download`
  for a crate of at least `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or
  published (hosted) is a `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** `config.json`, the sparse index files,
  search, every `HEAD`, small crates, and everything when the tenant's store
  cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, checked against
  the index `cksum`, stored and then redirected like a hit. In `direct` mode the
  miss streams to the client.
- An unauthenticated request is `401` and a reserved name is `403`, never a
  redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: the index still comes from kurra and carries each version's `cksum`
(the crate's sha256), which Cargo checks against the downloaded file, so a crate
changed in the bucket is refused. Redirected bytes are metered as
`bytes_redirected`, streamed bytes as `bytes_served`.

## Current features

- Mirror: per-registry upstream and credential, `config.json` rewrite,
  per-crate sparse-index live-proxy with stale serving, cache-through `.crate`
  download from the announced location with `cksum` verification, and the
  reserved-name check.
- Raw-`Authorization`-header inbound auth (`withCargoAuth`), matching RFC 3139
  and the Cargo Book.
- The `auth-required: true` + 401-then-retry bootstrap real `cargo` clients
  expect on first contact with an unfamiliar registry (see [auth.md](auth.md)).
- Hosted registries: `cargo publish`, yank, unyank and a generated sparse
  index, verified against a real `cargo` client (publish, resolve, build
  including a renamed dependency behind a `dep:` feature, yank and unyank),
  admin removal with restore and purge, the pending-claim reaper, strict
  mode, the ever-hosted record that feeds the mirrors' deny list, the
  public-name guardrail with admin overrides, and release of names.
- Verified against real `cargo` for hosted registries and mirrors, with and
  without an upstream credential, in the real-client matrix
  (`make test-clients-run E=cargo`, `tests/scripts/matrix/cargo.sh`): publish,
  `cargo add`, builds with pinned lockfiles on a clean cache, yank and
  `--undo`, a renamed dependency, removal and restore, strict mode and the
  403 on a mirror for a hosted name.

## SLSA/in-toto build provenance

`cargo publish`'s wire format is a rigid two-part frame with no room for an
attestation attachment without crates.io itself changing the protocol (open
upstream issues track this; not shipped): a real, permanent protocol limit,
not something more kurra-side work would close. No native hook exists here the
way npm/PyPI/Maven have. The generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`: see `docs/npm/README.md`)
still works against a self-published crate today; nothing populates it
automatically yet.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For Cargo, the publish time is the `pubtime` of the sparse-index line. The sparse-index files list every version as the upstream
does, so a request for a too-new crate, including one a range selects or a lockfile pins (`cargo build --locked`), is refused with
`451` and a message that names the policy and the age it requires. Cargo prints that message after its "failed to get successful
HTTP response" line.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

## Missing features / known gaps

- A mirror's index files are not served from a time-to-live cache: each
  request revalidates with the upstream (a conditional request, so a 304 is
  cheap) and the cached copy is used only as the stale fallback. kurra's
  own 304 to cargo saves the transfer, not the upstream round trip.
- A mirror's `cargo search` is an empty result; hosted registries answer 501.
- The public-name check asks each spelling of a name for up to three `-`/`_`
  positions; a crate with more separators is asked in its all-hyphen and
  all-underscore spellings only, so an upstream crate spelled with a mix of the
  two is not found by it.
- A dependency warning covers crates.io dependencies only; a dependency on
  another registry is not checked.
- A removal does not reach builds whose cargo cache already holds the crate.
- `cargo owner --add`/`--remove` is refused (501) on hosted registries.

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
| Registry signature | — Not offered |  | Cargo registries publish nothing to verify a crate against. |
| Build attestation | — Not offered |  | crates.io publishes no build attestations: its trusted publishing design leaves provenance verification out of scope. |
| Digest check | ● Covered |  | The cksum (SHA-256) in the sparse index. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | — Not offered |  | A crate is published without a signature. |
| Build attestation | — Not offered |  | A crate is published without an attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
