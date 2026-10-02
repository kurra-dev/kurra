# Cargo: authentication and authorization

`withCargoAuth` requires the kurra token as a **raw, unscoped**
`Authorization: <token>` header: no `Bearer` prefix, unlike npm/NuGet.
Per RFC 3139 ("registry auth") and the current Cargo Book: "Cargo
includes the Authorization header for requests that require
authentication. The header value is the API token." Verified against a real
`cargo`; see `tests/cargo/README.md`.

After the token is checked, `api.ResolveRegistry` maps the path's slug to one
of the token's own tenant's Cargo registries (404 otherwise) and checks the
permission the request needs: reads need only a valid token; `PUT` and
`DELETE` (publish, yank, unyank, owners) need `cargo:publish`. Publishing to a
hosted registry also needs the organization's hosted-registry license, checked
per publish.

## The `auth-required` bootstrap

`cargo` requests `config.json` unauthenticated on first contact with a
registry it knows nothing about yet. Every kurra route requires a
valid token unconditionally, so that first request 401s; per RFC 3139,
`cargo` automatically retries once with `Authorization` attached. The
`config.json` kurra serves (generated for a hosted registry, rewritten for a
mirror) always sets `"auth-required": true`, so a real `cargo` client keeps
sending the header on every later index and download request for the registry
without repeating that 401-then-retry dance.

Cargo sends the token to whatever host `api` names (publish, yank, owner,
search), so `api` always points at the registry's own URL, built on the
configured `KURRA_BASE_URL`.

## Outbound credential

A tenant can configure an outbound credential for the `cargo` ecosystem
(`Scheme:"raw"`, matching kurra's own inbound convention) so
kurra's fetch to `static.crates.io` is authenticated. Attached on the cached
`.crate` download and on the sparse-index file (`FetchMetadataLive`); only
`config.json` is always anonymous. If a configured credential cannot be
resolved, the fetch fails with 502 rather than falling back to anonymous.
