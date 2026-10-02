# Cargo

A pull-through cache implementing [Cargo's sparse registry
protocol](https://doc.rust-lang.org/cargo/reference/registry-index.html)
in front of `index.crates.io` (index) and `static.crates.io` (download
CDN). `internal/registry/cargo` fetches `.crate` files;
`internal/api/cargo.go` owns the protocol under one catch-all route:
gin's route tree won't let a wildcard share a parent node with a static
sibling at all, and cargo genuinely needs three shapes directly under
`/cargo/` (`config.json`, a fixed download path, and an arbitrary-depth
sparse-index path).

`GET /cargo/config.json` live-proxies the registry's root config, with
`dl` rewritten to kurra's own download route and `auth-required`
forced to `true` (see the auth bootstrap note below); `api` is rewritten
to kurra's own base only when publish is configured (see below);
otherwise left pointing at the real `crates.io`. A per-crate sparse-index
file (e.g. `GET /cargo/li/bc/libc`) is live-proxied, treated as mutable
the same way npm's package doc is. `GET /cargo/api/v1/crates/{crate}/
{version}/download` is cache-through.

A tenant can also use kurra as the *origin* for its own crates
(`api.Deps.CargoHosted`, implemented by `internal/cargohosted`, open
source like the mirror). Publishing needs the hosted-registry license
(`entitlement.FeatureHostedRegistry`), checked per request: an
unlicensed organization's `cargo publish` is answered `403` in cargo's
JSON error shape, which cargo prints. Reading published crates, yank and
unyank are never license-gated, so a lapsed organization keeps serving.
Every request checks a tenant's own published crate name first, falling
through to the index.crates.io mirror only if nothing's been published
by that name.
`cargo publish`'s binary-framed `PUT /api/v1/crates/new` is implemented
for real (the cksum is always server-computed from the uploaded
`.crate`, never trusted from the client); `cargo yank`/`cargo unyank`
are real state transitions, not stubs. The served sparse-index document
is built from stored version rows on every read, remapping each
dependency's publish-payload `version_req` key to the index format's
own `req` key, and swapping a renamed dependency's `name`/`package`
(`explicit_name_in_toml`) to the index's convention.
`cargo owner` is a documented no-op stub: see the gap below.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `config.json` live-proxy + rewrite, per-crate sparse-index live-proxy,
  cache-through `.crate` download: same coalescing/fetch-mode/credential
  support every fixed-upstream ecosystem gets. A not-yet-cached `.crate`
  is verified against its index line's `cksum` (sha256) before it is
  stored or served: a mismatch is 502 and nothing is cached.
- Raw-`Authorization`-header inbound auth (`withCargoAuth`), matching
  RFC 3139 and the current Cargo Book.
- The `auth-required: true` + 401-then-retry bootstrap real `cargo`
  clients expect on first contact with an unfamiliar registry (see
  [auth.md](auth.md)).
- Self-hosted publish: a tenant's own published crates, kurra as origin
  rather than a mirror, including real `publish`/`yank`/`unyank`, with
  publishing gated by the hosted-registry license. See the paragraph
  above and `internal/cargohosted`.

## SLSA/in-toto build provenance

`cargo publish`'s wire format is a rigid two-part frame (`[u32
json_len][json metadata][u32 crate_len][crate bytes]`), with no room for
an attestation attachment without crates.io itself changing the
protocol (open upstream issues track this; not shipped): a real,
permanent protocol limit, not something more kurra-side work would
close. No native hook exists here the way npm/PyPI/Maven have. The
generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`: see
`docs/npm/README.md`) still works against a self-published crate today;
nothing populates it automatically yet.

## Missing features / known gaps

- **Nothing here has been run against a real `cargo`/`rustc` binary**:
  neither is installed in any environment this was built in. What's
  verified: the real upstream shapes (`index.crates.io/config.json`, real
  per-crate index files) fetched directly with `curl`, the adapter's
  `.crate` download against real `static.crates.io`, and `curl` against a
  running kurra server. The raw-`Authorization`-header auth scheme in
  particular is the least-confidence part of this implementation: if a
  real `cargo` 401s, that's the first thing to check.
- The sparse-index file goes through `cache.Gateway.FetchMetadataLive`
  (credentialed, rate-limited, coalesced, conditional requests). `config.json`
  does not: it is fetched with a plain `http.DefaultClient` call, so it is
  anonymous, outside the per-upstream rate limit, and has no coalescing or
  conditional requests.
- Single fixed upstream pair: no per-tenant private-registry hostname.
- **Self-hosted publish's own documented gaps**: `cargo owner --add`/`--remove` is a no-op stub: kurra has
  no per-crate ownership model separate from tenant RBAC, so these
  always report success without persisting anything. This is also the
  first real exercise of Cargo's wire protocol anywhere in this
  codebase: the raw-`Authorization`-header auth scheme noted above as
  unverified applies equally to the new publish/yank/unyank routes,
  since they reuse the same `withCargoAuth` middleware.
