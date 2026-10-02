# Cargo

Cargo is served per registry. A tenant has any number of Cargo registries,
each with a slug, and every Cargo URL is `/cargo/<slug>/...`: point the
client at `sparse+https://<kurra>/cargo/<slug>/` (the sparse registry
protocol, [Cargo's registry
index](https://doc.rust-lang.org/cargo/reference/registry-index.html)). A
registry is either a **mirror**, a pull-through cache in front of
`index.crates.io` (index) and `static.crates.io` (download CDN), or
**hosted**, where the tenant publishes its own crates and kurra is the
origin. Every tenant starts with a mirror whose slug is `crates`. An unknown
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

A mirror serves the public crates.io through the registry's prefix.
`GET /cargo/<slug>/config.json` live-proxies the upstream's root config with
`dl` and `api` rewritten to the registry's own URL
(`<base URL>/cargo/<slug>/api/v1/crates` and `<base URL>/cargo/<slug>`; the
base URL is the configured `KURRA_BASE_URL`, never the request's `Host`
header) and `auth-required` forced to `true` (see [auth.md](auth.md)). A
per-crate sparse-index file (e.g. `GET /cargo/<slug>/li/bc/libc`) is
live-proxied, treated as mutable the same way npm's package doc is.
`GET /cargo/<slug>/api/v1/crates/{crate}/{version}/download` is cache-through:
a not-yet-cached `.crate` is verified against its index line's `cksum`
(sha256) before it is stored or served, and a mismatch is 502 with nothing
cached. The mirror still uses the built-in crates.io upstream and its
existing cache keys. Same coalescing, fetch-mode and credential support every
fixed-upstream ecosystem gets.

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
version's bytes with its `Content-Length`. A yanked version stays
downloadable (that is what yanking means). A miss is a 404; a storage failure
is a 502 or 424, never a 404 that looks like a removal.

### Yank, unyank, owners

`DELETE .../{crate}/{version}/yank` and `PUT .../{crate}/{version}/unyank` flip
the version's `yanked` flag, a real state transition shown in the index line.
`cargo owner` is a documented no-op: kurra has no per-crate ownership model
separate from tenant RBAC, so `GET .../owners` reports the tenant as the sole
owner and the mutations always report success without persisting anything.

## Current features

- Mirror: `config.json` live-proxy and rewrite, per-crate sparse-index
  live-proxy, cache-through `.crate` download with `cksum` verification.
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

- The sparse-index file goes through `cache.Gateway.FetchMetadataLive`
  (credentialed, rate-limited, coalesced, conditional requests). A mirror's
  `config.json` does not: it is fetched with a plain `http.DefaultClient` call,
  so it is anonymous, outside the per-upstream rate limit, and has no coalescing
  or conditional requests.
- A mirror uses the single built-in crates.io upstream pair; its registry
  row's `upstream_url` and credential are not read.
- Hosted registries have no removal, retention, reservation or strict-mode
  controls, and the index carries no ETag. A publish whose process dies
  between the claim and the write leaves a pending row that nothing cleans
  up, which keeps that version from being published again.
- `cargo owner --add`/`--remove` is a no-op (see above).
- Search (`GET /api/v1/crates?q=`) is not implemented (404).
