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
mirror are refused (405). The same crate name in two hosted registries (even
of one tenant) is two independent crates. `api.CargoHosted` is an interface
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
layout), as on crates.io: one NDJSON line per ready version, oldest first,
naming the crate as it was first published. Each dependency's publish-payload
`version_req` key becomes the index format's `req`, and a renamed dependency
(`package = "..."` in `Cargo.toml`) has its `name` and `package` swapped to
the index's convention: `name` is the name in `Cargo.toml`, `package` the real
crate. `cksum` is always the sha256 of the stored `.crate`; a `cksum` in the
publish metadata is dropped. A crate with no ready version, or none at all, is
404.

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
publish and every yank or unyank that changes a flag increments, so a yank of
an already-yanked version changes nothing), a `Last-Modified`, and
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
for an invalid payload, name or version; `403` when not licensed or the token
lacks `cargo:publish`; `404` for an unknown registry; `405` on a mirror; `409`
when the version (or another spelling of it) is already published
("crate version 1.0.0 is already uploaded"), when another publish of it is in
progress (with `Retry-After`), or when it was removed earlier and can never be
published again; `413` over the size limit; `424` when the tenant has no
storage bucket configured. A real `cargo publish` pre-checks the index and
never sends a duplicate itself, so the `409` is for other clients and races.

### Download

`GET /cargo/<slug>/api/v1/crates/{crate}/{version}/download` serves a ready
version's bytes with its `Content-Length`, a strong `ETag` (the sha256, equal
to the index `cksum`), `Last-Modified` and `Accept-Ranges: bytes`. A matching
`If-None-Match` is a `304`, `HEAD` answers the headers, and a `Range` request
is answered `206` (served from a temporary copy, since storage streams whole
objects). A yanked version stays downloadable (that is what yanking means). A
miss is a 404; a storage failure is a 502 or 424, never a 404 that looks like
a removal. Downloads are metered as hosted reads through the governance seam;
a HEAD or a 304 serves no bytes and is not counted.

### Yank, unyank, owners, search

`DELETE .../{crate}/{version}/yank` and `PUT .../{crate}/{version}/unyank` flip
the version's `yanked` flag, shown in the index line. The version stays
downloadable and listed, nothing is removed or purged, and it is reversible at
any time; cargo's resolver skips a yanked version for new resolutions and
still builds a lockfile that pins it. Both need `cargo:publish`, are not
license-gated, and answer `{"ok":true}` (also when the flag already had that
value; the audit line says `changed=false`). An unknown crate or version is a
404 with the message "no such published version".

`cargo owner --list` reports the tenant as the sole owner of a crate the
registry has (404 otherwise). `cargo owner --add`/`--remove` answer 501 and
change nothing: who may publish is managed with kurra's roles, not per crate.
`cargo search` against a hosted registry answers 501 ("search is not
supported by hosted registries"); cargo prints the message.

### Audit and metering

Every write goes through the governance seam: a publish, a yank, an unyank
and every refused attempt (missing `cargo:publish`, no license, invalid name
or payload, duplicate version, unknown version, owner change) is recorded with
the registry, crate, version, actor and outcome.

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
  including a renamed dependency behind a `dep:` feature, yank and unyank).

## SLSA/in-toto build provenance

`cargo publish`'s wire format is a rigid two-part frame with no room for an
attestation attachment without crates.io itself changing the protocol (open
upstream issues track this; not shipped): a real, permanent protocol limit,
not something more kurra-side work would close. No native hook exists here the
way npm/PyPI/Maven have. The generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`: see `docs/npm/README.md`)
still works against a self-published crate today; nothing populates it
automatically yet.

## Missing features / known gaps

- A mirror's index files are not served from a time-to-live cache: each
  request revalidates with the upstream (a conditional request, so a 304 is
  cheap) and the cached copy is used only as the stale fallback. kurra's
  own 304 to cargo saves the transfer, not the upstream round trip.
- A mirror's `cargo search` is an empty result; hosted registries answer 501.
- Hosted registries have no removal, retention, reservation or strict-mode
  controls. A publish whose process dies between the claim and the write
  leaves a pending row that nothing cleans up, which keeps that version from
  being published again.
- `cargo owner --add`/`--remove` is refused (501) on hosted registries.
