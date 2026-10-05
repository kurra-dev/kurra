# Cargo: authentication and authorization

`withCargoAuth` requires the kurra token as a **raw, unscoped**
`Authorization: <token>` header: no `Bearer` prefix, unlike npm/NuGet.
Per RFC 3139 ("registry auth") and the current Cargo Book: "Cargo
includes the Authorization header for requests that require
authentication. The header value is the API token." Verified against a real
`cargo`; see `tests/cargo/README.md`.

Only the raw value is accepted: a `Bearer ` or `Basic` header is a 401. That
is what every built-in credential provider of cargo (`cargo:token`, the
platform keychains, `cargo:token-from-stdout`) sends.

A 401 carries `WWW-Authenticate: Cargo login_url="<base URL>/"`, the
challenge an authenticated Cargo registry answers with (see the [credential
provider protocol](https://doc.rust-lang.org/cargo/reference/credential-provider-protocol.html)),
so a credential provider can show where to get a token. The 401 body is plain
text.

After the token is checked, `api.ResolveRegistry` maps the path's slug to one
of the token's own tenant's Cargo registries (404 otherwise). Reads need only
a valid token; `PUT` and `DELETE` need `cargo:publish` (publish, owners) or
`cargo:delete` (yank and unyank; `cargo:publish` does not imply it), which the
hosted handler checks itself so that a refused attempt is audited with the
crate it named. A mirror refuses all of them: a token without the permission
the request needs (`cargo:delete` for a yank or unyank) gets 403, one with it
gets 405.
Publishing to a hosted registry also needs the organization's hosted-registry
license, checked per publish.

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

A mirror registry can reference a shared upstream credential
(`upstream_credential_id`). With the `raw` scheme it is sent as an
unprefixed `Authorization: <token>` header, the way cargo itself sends it;
`bearer` and `basic` work for upstreams that want them. It is attached to
`config.json`, to sparse-index files and to the `.crate` download, but only
to requests for the index host's own origin: a download location on another
host (as crates.io's CDN is) never receives it. A mirror with no credential
fetches anonymously and sends no `Authorization` header at all, not even the
client's own token. If a configured credential cannot be resolved (deleted,
another tenant's, a decrypt failure), the request fails with 502 and nothing
is sent upstream; it does not fall back to anonymous.
