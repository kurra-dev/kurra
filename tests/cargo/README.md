# Cargo cache test

Validates kurra's Cargo (sparse registry protocol) pull-through cache.

**Caveat**: neither `cargo` nor `rustc` is installed in this environment,
so none of this has been run against a real `cargo` client. What's
actually been verified is:

- The exact shape of upstream `https://index.crates.io/config.json` and a
  real per-crate index file (`libc`, `cfg-if`), fetched with `curl` while
  building the adapter.
- kurra's `config.json` rewrite and per-crate index proxy, exercised
  directly (not through a running server) against the real
  `index.crates.io` upstream.
- A real `.crate` download (`libc` 0.1.0) fetched through the
  `registry.Adapter` exactly as `cache.Gateway` would call it.
- The `curl` steps below, against a running kurra server.

The auth scheme (`withCargoAuth`) is implemented per RFC 3139 ("registry
auth") and the current Cargo Book: cargo sends the token as a raw
`Authorization: <token>` header, with **no** `Bearer` prefix — unlike
npm/NuGet, which do. This is what the spec says, but it has not been
confirmed against a real `cargo` binary. If the `cargo` steps below 401,
that mismatch — or `auth-required` handling in `config.json` — is the
first thing to check.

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

```sh
curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/config.json
# -> "dl" is rewritten to point back at kurra; "auth-required":true

curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/li/bc/libc | head -c 300
# -> newline-delimited JSON, one line per published libc version, proxied live

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/api/v1/crates/libc/0.2.169/download
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/api/v1/crates/libc/0.2.169/download
# cache hit
```

Note the header is `Authorization: $KURRA_TOKEN` — no `Bearer` prefix,
unlike npm/NuGet's curl steps.

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"cargo"`
with `CacheHitCount >= 1`.

## Run (cargo CLI, if installed — unverified)

Add a `[registries]` entry pointing at kurra's sparse index and a
matching credential in `credentials.toml` (`$CARGO_HOME/credentials.toml`,
usually `~/.cargo/credentials.toml`):

```toml
# .cargo/config.toml (in a throwaway project, or $CARGO_HOME/config.toml)
[registries]
kurra = { index = "sparse+http://localhost:8080/cargo/" }
```

```toml
# $CARGO_HOME/credentials.toml
[registries.kurra]
token = "cg_..."
```

```sh
mkdir -p /tmp/kurra-cargo-test && cd /tmp/kurra-cargo-test
cargo init --name kurra_test
cargo add libc --registry kurra
cargo build
```

If this 401s instead of resolving, see the caveat above — the raw-token
`Authorization` header is the part of this implementation with the least
real-client confidence.

## Publish flow (enterprise-only — `make dev-up-ee`)

Self-hosted publish — a tenant's own published crates, kurra as *origin*
rather than a mirror — is gated behind
`entitlement.FeaturePrivateRegistry`. `make dev-up`'s OSS build never
has it; bring up `make dev-up-ee` instead (mints a fully-featured local
dev license — see `make/Makefile.enterprise.mk`).

`cargo publish`'s real wire protocol is `PUT /cargo/api/v1/crates/new`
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
  http://localhost:8080/cargo/api/v1/crates/new
# -> {"warnings":{"invalid_categories":[],"invalid_badges":[],"other":[]}}

# Sparse-index path for "kurrapub" (8 chars, IndexPath's default
# 2/2-prefix case): server-built from Store rows, cksum server-computed
curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/ku/rr/kurrapub
# -> {"name":"kurrapub","vers":"1.0.0","deps":[],"cksum":"...","features":{},"yanked":false,"links":null}

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/api/v1/crates/kurrapub/1.0.0/download
# -> 200

# Re-publishing the exact same version is rejected — immutable once published
curl -s -w "\n%{http_code}\n" -X PUT -H "Authorization: $KURRA_TOKEN" \
  --data-binary @/tmp/cargo-publish-body.bin \
  http://localhost:8080/cargo/api/v1/crates/new
# -> {"errors":[{"detail":"cannot publish over the previously published version"}]}
# -> 409
```

`cargo yank`/`cargo unyank` are real state transitions, not admin-API
stubs — flip the sparse-index line's `"yanked"` field in place:

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE -H "Authorization: $KURRA_TOKEN" \
  http://localhost:8080/cargo/api/v1/crates/kurrapub/1.0.0/yank
# -> 200

curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/ku/rr/kurrapub | grep -o '"yanked":[a-z]*'
# -> "yanked":true
```

`cargo owner` is a documented no-op stub — kurra's own RBAC already
governs who may publish, so there's no separate per-crate ownership
model:

```sh
curl -s -H "Authorization: $KURRA_TOKEN" http://localhost:8080/cargo/api/v1/crates/kurrapub/owners
# -> {"users":[{"id":1,"login":"<tenant-id>","name":"Tenant <tenant-id>"}]}
```

Confirm with `../README.md`'s usage check — a *tenant's own* published
crates are tracked under `Ecosystem` `"cargo-published"`, separately
from the `"cargo"` mirror above; `CacheHitCount >= 1` once the download
above has run.
