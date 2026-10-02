# Cargo: API reference

Every route is under `/cargo/<slug>/`, behind the Cargo auth middleware and
registry resolution: an unknown slug is a 404 and a write needs the
`cargo:publish` permission (403 otherwise, and the refusal is audited).
Errors are `{"errors":[{"detail":"..."}]}`. The old unprefixed `/cargo/...`
routes no longer exist.

Protocol references: [registry index](https://doc.rust-lang.org/cargo/reference/registry-index.html),
[registry web API](https://doc.rust-lang.org/cargo/reference/registry-web-api.html),
[credential provider protocol](https://doc.rust-lang.org/cargo/reference/credential-provider-protocol.html).

## Wire protocol

`GET /cargo/<slug>/*path` serves the read side:

| `path` matches | Mirror | Hosted |
|---|---|---|
| `config.json` | the upstream's config fetched with the registry's credential; `dl`, `api` rewritten to the registry's URL, `auth-required` forced `true`; 502 if it cannot be read or rewritten | generated: `dl`, `api` under the registry's URL, `auth-required: true` |
| `api/v1/crates/{crate}/{version}/download` | cache-through `.crate` download from the location the upstream's config announces, verified against the index `cksum`; 403 for a reserved name; 404 for a crate the upstream lacks | a ready version's bytes with a strong `ETag` (the sha256), `Last-Modified`, `Accept-Ranges`; conditional GET, HEAD and Range are answered; 404 otherwise |
| `api/v1/crates?q=` | `cargo search`: an empty result, `{"crates":[],"meta":{"total":0}}` | 501 in Cargo's error shape: hosted registries keep no search index |
| `api/v1/crates/{crate}/owners` | 404 | the tenant as the sole owner of a crate the registry has; 404 for any other |
| anything else (a sparse-index path, e.g. `li/bc/libc`) | live-proxied per-crate index file with an `ETag` derived from the bytes (a matching `If-None-Match` is a 304), stale when the upstream is down; 403 for a reserved name; 404 if the path doesn't match the crate name's own computed index location | built from the registry's rows, with an `ETag` and `Last-Modified` that change on every publish and every yank or unyank that changes a flag, so `If-None-Match` and `If-Modified-Since` are answered 304 from one indexed read; HEAD works; 404 for a crate it has no ready version of |

`HEAD` is answered on a hosted registry (headers only); a mirror answers it
405. Cargo itself sends only GET, PUT and DELETE.

Writes (hosted registries only; a mirror answers 405 after the permission
check):

| Request | Notes |
|---|---|
| `PUT api/v1/crates/new` | `cargo publish`. `<u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate bytes>`. Needs the hosted-registry license. Success is `200` with `{"warnings":{"invalid_categories":[],"invalid_badges":[],"other":[]}}`. |
| `DELETE api/v1/crates/{crate}/{version}/yank` | `cargo yank`: sets the flag, `{"ok":true}`. Yanking a yanked version is also ok and changes nothing. 404 for a version that does not exist. |
| `PUT api/v1/crates/{crate}/{version}/unyank` | `cargo yank --undo`. |
| `PUT`/`DELETE api/v1/crates/{crate}/owners` | `cargo owner --add`/`--remove`: 501, nothing changes; who may publish is managed with kurra's roles. |

Every write is audited with the registry, crate, version, actor and outcome,
including attempts that were refused (missing permission, no license, invalid
payload, a duplicate, an unknown version, an owner change). A yank or unyank
is recorded as `hosted.yank` / `hosted.unyank`.

## Admin API (shared, not Cargo-specific)

Registries (`/api/v1/tenants/{tenantID}/registries`, with
`"ecosystem":"cargo"` and `"kind":"hosted"` or `"mirror"`) and upstream
credentials are managed through the shared registry API. Purging a removed
registry deletes its crate rows and its content under the registry's storage
prefix. No Cargo-specific admin routes.
