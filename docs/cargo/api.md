# Cargo: API reference

Every route is under `/cargo/<slug>/`, behind the Cargo auth middleware and
registry resolution: an unknown slug is a 404 and a write needs the
`cargo:publish` permission (403 otherwise). Errors are
`{"errors":[{"detail":"..."}]}`. The old unprefixed `/cargo/...` routes no
longer exist.

## Wire protocol

`GET /cargo/<slug>/*path` serves the read side:

| `path` matches | Mirror | Hosted |
|---|---|---|
| `config.json` | the upstream's config fetched with the registry's credential; `dl`, `api` rewritten to the registry's URL, `auth-required` forced `true`; 502 if it cannot be read or rewritten | generated: `dl`, `api` under the registry's URL, `auth-required: true` |
| `api/v1/crates/{crate}/{version}/download` | cache-through `.crate` download from the location the upstream's config announces, verified against the index `cksum`; 403 for a reserved name; 404 for a crate the upstream lacks | a ready version's bytes; 404 otherwise |
| `api/v1/crates/{crate}/owners` | 404 | the tenant as the sole synthetic owner |
| anything else (a sparse-index path, e.g. `li/bc/libc`) | live-proxied per-crate index file, stale when the upstream is down; 403 for a reserved name; 404 if the path doesn't match the crate name's own computed index location | built from the registry's rows; 404 for a crate it has no ready version of |

Writes (hosted registries only; a mirror answers 405):

| Request | Notes |
|---|---|
| `PUT api/v1/crates/new` | `cargo publish`. `<u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate bytes>`. Needs the hosted-registry license. |
| `DELETE api/v1/crates/{crate}/{version}/yank` | `cargo yank`. |
| `PUT api/v1/crates/{crate}/{version}/unyank` | `cargo yank --undo`. |
| `PUT`/`DELETE api/v1/crates/{crate}/owners` | `cargo owner --add`/`--remove`: a no-op that reports success. |

## Admin API (shared, not Cargo-specific)

Registries (`/api/v1/tenants/{tenantID}/registries`, with
`"ecosystem":"cargo"` and `"kind":"hosted"` or `"mirror"`) and upstream
credentials are managed through the shared registry API. Purging a removed
registry deletes its crate rows and its content under the registry's storage
prefix. No Cargo-specific admin routes.
