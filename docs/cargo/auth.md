# Cargo — authentication and authorization

`withCargoAuth` requires the cachegate token as a **raw, unscoped**
`Authorization: <token>` header — no `Bearer` prefix, unlike npm/NuGet.
Per RFC 3139 ("registry auth") and the current Cargo Book: "Cargo
includes the Authorization header for requests that require
authentication. The header value is the API token." **Not verified
against a real `cargo`/`rustc` binary** — neither is available in any
environment this was built in — so this is the ecosystem with the least
real-client confidence in its auth scheme; see `tests/cargo/README.md`.
No RBAC beyond token validity — the fetch path is read-only.

## The `auth-required` bootstrap

`cargo` requests `config.json` unauthenticated on first contact with a
registry it knows nothing about yet. Every cachegate route requires a
valid token unconditionally, so that first request 401s; per RFC 3139,
`cargo` automatically retries once with `Authorization` attached. The
`config.json` cachegate serves always sets `"auth-required": true`, so a
real `cargo` client keeps sending the header on every later index and
download request for the registry without repeating that 401-then-retry
dance.

## Outbound credential

A tenant can configure an outbound credential for the `cargo` ecosystem
(`Scheme:"raw"`, matching cachegate's own inbound convention) so
cachegate's fetch to `static.crates.io` is authenticated. Attached only
on the cached `.crate` download — both live-proxied routes (`config.json`,
the sparse-index file) are always anonymous, same gap as every other
fixed-upstream ecosystem here.
