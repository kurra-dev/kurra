# Cargo cache test

Validates cachegate's Cargo (sparse registry protocol) pull-through cache.

**Caveat**: neither `cargo` nor `rustc` is installed in this environment,
so none of this has been run against a real `cargo` client. What's
actually been verified is:

- The exact shape of upstream `https://index.crates.io/config.json` and a
  real per-crate index file (`libc`, `cfg-if`), fetched with `curl` while
  building the adapter.
- cachegate's `config.json` rewrite and per-crate index proxy, exercised
  directly (not through a running server) against the real
  `index.crates.io` upstream.
- A real `.crate` download (`libc` 0.1.0) fetched through the
  `registry.Adapter` exactly as `cache.Gateway` would call it.
- The `curl` steps below, against a running cachegate server.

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
doesn't yet know whether the registry needs one. cachegate's `/cargo`
routes require a valid token unconditionally, like every other ecosystem,
so that first request 401s — per RFC 3139, `cargo` automatically retries
it once with `Authorization` included. The `config.json` cachegate serves
always sets `"auth-required": true`, so `cargo` then keeps sending the
header on every later index and download request for this registry
without repeating that dance.

## Run (curl — verified)

```sh
curl -s -H "Authorization: $CACHEGATE_TOKEN" http://localhost:8080/cargo/config.json
# -> "dl" is rewritten to point back at cachegate; "auth-required":true

curl -s -H "Authorization: $CACHEGATE_TOKEN" http://localhost:8080/cargo/li/bc/libc | head -c 300
# -> newline-delimited JSON, one line per published libc version, proxied live

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $CACHEGATE_TOKEN" \
  http://localhost:8080/cargo/api/v1/crates/libc/0.2.169/download
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $CACHEGATE_TOKEN" \
  http://localhost:8080/cargo/api/v1/crates/libc/0.2.169/download
# cache hit
```

Note the header is `Authorization: $CACHEGATE_TOKEN` — no `Bearer` prefix,
unlike npm/NuGet's curl steps.

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"cargo"`
with `CacheHitCount >= 1`.

## Run (cargo CLI, if installed — unverified)

Add a `[registries]` entry pointing at cachegate's sparse index and a
matching credential in `credentials.toml` (`$CARGO_HOME/credentials.toml`,
usually `~/.cargo/credentials.toml`):

```toml
# .cargo/config.toml (in a throwaway project, or $CARGO_HOME/config.toml)
[registries]
cachegate = { index = "sparse+http://localhost:8080/cargo/" }
```

```toml
# $CARGO_HOME/credentials.toml
[registries.cachegate]
token = "cg_..."
```

```sh
mkdir -p /tmp/cachegate-cargo-test && cd /tmp/cachegate-cargo-test
cargo init --name cachegate_test
cargo add libc --registry cachegate
cargo build
```

If this 401s instead of resolving, see the caveat above — the raw-token
`Authorization` header is the part of this implementation with the least
real-client confidence.
