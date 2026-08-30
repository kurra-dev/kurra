# Cargo

A pull-through cache implementing [Cargo's sparse registry
protocol](https://doc.rust-lang.org/cargo/reference/registry-index.html)
in front of `index.crates.io` (index) and `static.crates.io` (download
CDN). `internal/registry/cargo` fetches `.crate` files;
`internal/api/cargo.go` owns the protocol under one catch-all route —
gin's route tree won't let a wildcard share a parent node with a static
sibling at all, and cargo genuinely needs three shapes directly under
`/cargo/` (`config.json`, a fixed download path, and an arbitrary-depth
sparse-index path).

`GET /cargo/config.json` live-proxies the registry's root config, with
`dl` rewritten to cachegate's own download route and `auth-required`
forced to `true` (see the auth bootstrap note below); `api` is left
pointing at the real `crates.io` — cachegate doesn't implement the
publish/yank/owners web API. A per-crate sparse-index file (e.g.
`GET /cargo/li/bc/libc`) is live-proxied, treated as mutable the same way
npm's package doc is. `GET /cargo/api/v1/crates/{crate}/{version}/
download` is cache-through.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `config.json` live-proxy + rewrite, per-crate sparse-index live-proxy,
  cache-through `.crate` download — same coalescing/fetch-mode/credential
  support every fixed-upstream ecosystem gets.
- Raw-`Authorization`-header inbound auth (`withCargoAuth`), matching
  RFC 3139 and the current Cargo Book.
- The `auth-required: true` + 401-then-retry bootstrap real `cargo`
  clients expect on first contact with an unfamiliar registry (see
  [auth.md](auth.md)).

## Missing features / known gaps

- **Nothing here has been run against a real `cargo`/`rustc` binary** —
  neither is installed in any environment this was built in. What's
  verified: the real upstream shapes (`index.crates.io/config.json`, real
  per-crate index files) fetched directly with `curl`, the adapter's
  `.crate` download against real `static.crates.io`, and `curl` against a
  running cachegate server. The raw-`Authorization`-header auth scheme in
  particular is the least-confidence part of this implementation — if a
  real `cargo` 401s, that's the first thing to check.
- Same as npm/PyPI/NuGet/Go: both live-proxied routes (`config.json`, the
  sparse-index file) bypass `cache.Gateway` — no credential, no
  per-upstream rate limit, no coalescing, no conditional requests.
- No publish/yank/owners API (`api` in `config.json` still points at real
  `crates.io`) — read-only cache.
- Single fixed upstream pair — no per-tenant private-registry hostname.
