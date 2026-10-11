# Cargo cache test

Validates kurra's Cargo (sparse registry protocol) pull-through cache.

**Verified 2026-09-23 against a real `cargo 1.98.1`/`rustc 1.98.1`**
(a prior session's "neither is installed" caveat only ever described
that session's own sandbox, not a property of this repo or CI — see
`tests/scripts/functional-cargo.sh`'s real-client section, gated on
`command -v cargo` since a CI runner without the Rust toolchain
installed still needs to skip it gracefully, not fail). `cargo init &&
cargo add libc --registry kurra && cargo build` completed end to end
against a real kurra instance: index fetch, dependency resolution, the
real `.crate` download, and a second build (after clearing cargo's own
local package cache) landed as a genuine server-side cache hit
(confirmed via the admin usage API, `cache_hit_count` moved by exactly
1). The auth scheme (`withCargoAuth`) — a raw `Authorization: <token>`
header, no `Bearer` prefix, per RFC 3139 and the current Cargo Book —
is correct as implemented; kurra needed no fix.

**One real client-side wrinkle, not a kurra bug**: `cargo` 1.98 refuses
to use a registry requiring authentication unless a `credential-provider`
is configured for it (`error: authenticated registries require a
credential-provider to be configured` — a cargo feature that postdates
RFC 3139/the classic `credentials.toml`-only flow). Fixed client-side:
add `credential-provider = "cargo:token"` to the registry's `[registries]`
entry (see below) — nothing on kurra's side to change; this is exactly
the kind of caveat this verification pass exists to surface, and it's
now baked into the config example below and into
`functional-cargo.sh`.

See `../README.md` first for how to start the server and get a token.

## How cargo's auth bootstrap works here

`cargo` first requests `config.json` **without** the token, since it
doesn't yet know whether the registry needs one. kurra's `/cargo`
routes require a valid token unconditionally, like every other ecosystem,
so that first request 401s — per RFC 3139, `cargo` automatically retries
it once with `Authorization` included. The `config.json` kurra serves
always sets `"auth-required": true`, so `cargo` then keeps sending the
header on every later index and download request for this registry
without repeating that dance.

## Run (curl — verified)

Every Cargo URL carries the registry's slug; every tenant starts with a
mirror registry whose slug is `crates-io`.

```sh
curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/crates-io/config.json
# -> "dl" and "api" are rewritten to point back at the registry; "auth-required":true

curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/crates-io/li/bc/libc | head -c 300
# -> newline-delimited JSON, one line per published libc version, proxied live

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/crates-io/api/v1/crates/libc/0.2.169/download
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/crates-io/api/v1/crates/libc/0.2.169/download
# cache hit
```

Note the header is `Authorization: $KURRA_TOKEN` — no `Bearer` prefix,
unlike npm/NuGet's curl steps.

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"cargo"`
with `CacheHitCount >= 1`.

## Run (cargo CLI — verified)

Add a `[registries]` entry pointing at kurra's sparse index (with the
`credential-provider` setting the caveat above explains) and a matching
credential in `credentials.toml` (`$CARGO_HOME/credentials.toml`,
usually `~/.cargo/credentials.toml`):

```toml
# .cargo/config.toml (in a throwaway project, or $CARGO_HOME/config.toml)
[registries]
kurra = { index = "sparse+http://localhost:8080/cargo/crates-io/", credential-provider = "cargo:token" }
```

```toml
# $CARGO_HOME/credentials.toml
[registries.kurra]
token = "kurra_..."
```

```sh
mkdir -p /tmp/kurra-cargo-test && cd /tmp/kurra-cargo-test
cargo init --name kurra_test
cargo add libc --registry kurra
cargo build
```

`tests/scripts/functional-cargo.sh` runs this exact sequence (in an
isolated `mktemp -d` project and `CARGO_HOME`, never touching your real
`~/.cargo/`) automatically as part of `make test-functional E=cargo`,
skipping gracefully if `cargo`/`rustc` aren't on `PATH`.

## Publish flow (needs a license with the hosted-registry feature — `make dev-up EDITION=enterprise`)

Self-hosted publish — a tenant's own published crates, kurra as *origin*
rather than a mirror — goes to a **hosted** Cargo registry, which needs the
organization's license to include the hosted-registry feature. `make dev-up`
has none; `make dev-up EDITION=enterprise` mints a fully-featured local dev license (see
`make/Makefile.enterprise.mk`). Create a hosted registry first:

```sh
curl -s -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"cargo","kind":"hosted","slug":"main"}' \
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries
```

`cargo publish`'s real wire protocol is `PUT /cargo/<slug>/api/v1/crates/new`
with a body framed as `<u32 LE metadata length><metadata JSON><u32 LE
crate length><crate bytes>` — no `cargo` toolchain needed to build one,
`python3`'s `struct` module does the framing directly:

```sh
python3 - <<'EOF' > /tmp/cargo-publish-body.bin
import json, struct, sys
meta = json.dumps({"name": "kurrapub", "vers": "1.0.0", "deps": []}).encode()
crate = b"kurra publish-flow smoke test"
sys.stdout.buffer.write(struct.pack("<I", len(meta)) + meta + struct.pack("<I", len(crate)) + crate)
EOF
```

```sh
curl -s -X PUT -H "Authorization: $KURRA_TOKEN" \
  --data-binary @/tmp/cargo-publish-body.bin \
  http://localhost:8080/cargo/main/api/v1/crates/new
# -> {"warnings":{"invalid_categories":[],"invalid_badges":[],"other":[]}}

# Sparse-index path for "kurrapub" (8 chars, IndexPath's default
# 2/2-prefix case): built from the stored rows, cksum server-computed
curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/main/ku/rr/kurrapub
# -> {"cksum":"...","deps":[],"features":{},"links":null,"name":"kurrapub","vers":"1.0.0","yanked":false}

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/main/api/v1/crates/kurrapub/1.0.0/download
# -> 200

# Re-publishing the exact same version is rejected — immutable once published
curl -s -w "\n%{http_code}\n" -X PUT -H "Authorization: $KURRA_TOKEN" \
  --data-binary @/tmp/cargo-publish-body.bin \
  http://localhost:8080/cargo/main/api/v1/crates/new
# -> {"errors":[{"detail":"crate version `1.0.0` is already uploaded"}]}
# -> 409

# A crate the registry does not have is a 404 — never a fetch from crates.io
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/main/se/rd/serde
# -> 404
```

`cargo yank`/`cargo yank --undo` are real state transitions, not stubs — they
flip the sparse-index line's `"yanked"` field in place, and a yanked version
stays downloadable:

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/main/api/v1/crates/kurrapub/1.0.0/yank
# -> 200

curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/main/ku/rr/kurrapub | grep -o '"yanked":[a-z]*'
# -> "yanked":true
```

With a real `cargo`, point a registry at the hosted one and publish a crate
(`publish = ["kurra"]` is optional):

```toml
# .cargo/config.toml
[registries]
kurra = { index = "sparse+http://localhost:8080/cargo/main/", credential-provider = "cargo:token" }
```

```sh
cargo publish --registry kurra
```

`internal/cargohosted/cargo_client_test.go` drives the real client through
publish, resolve, build (a crate depending on another under a renamed name
through a `dep:` feature), yank and unyank against an in-process server, and
is skipped when `cargo` is not installed.

`cargo owner` is a documented no-op stub — kurra's own RBAC already
governs who may publish, so there's no separate per-crate ownership
model:

```sh
curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/main/api/v1/crates/kurrapub/owners
# -> {"users":[{"id":1,"login":"<tenant-id>","name":"Tenant <tenant-id>"}]}
```

Confirm with `../README.md`'s usage check — a *tenant's own* published
crates are tracked under `Ecosystem` `"cargo-published"`, separately
from the `"cargo"` mirror above; `CacheHitCount >= 1` once the download
above has run.
