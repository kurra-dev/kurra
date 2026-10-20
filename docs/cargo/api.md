# Cargo: API reference

Every route is under `/cargo/<slug>/`, behind the Cargo auth middleware and
registry resolution: an unknown slug is a 404 and a write needs the
`cargo:publish` permission, or `cargo:delete` for a yank or unyank (403
otherwise, and the refusal is audited). `cargo:publish` does not imply
`cargo:delete`.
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
| `api/v1/crates/{crate}/{version}/download` | cache-through `.crate` download from the location the upstream's config announces, verified against the index `cksum`; 403 for a reserved name; 404 for a crate the upstream lacks | a ready version's bytes with a strong `ETag` (the sha256), `Last-Modified`, `Accept-Ranges`; conditional GET, HEAD and Range are answered; 404 otherwise, also for a version an administrator removed (the message says so) |
| `api/v1/crates?q=` | `cargo search`: an empty result, `{"crates":[],"meta":{"total":0}}` | 501 in Cargo's error shape: hosted registries keep no search index |
| `api/v1/crates/{crate}/owners` | 404 | the tenant as the sole owner of a crate the registry has; 404 for any other |
| anything else (a sparse-index path, e.g. `li/bc/libc`) | live-proxied per-crate index file with an `ETag` derived from the bytes (a matching `If-None-Match` is a 304), stale when the upstream is down; 403 for a reserved name; 404 if the path doesn't match the crate name's own computed index location | built from the registry's rows, with an `ETag` and `Last-Modified` that change on every publish, every yank or unyank that changes a flag, and every removal and restore, so `If-None-Match` and `If-Modified-Since` are answered 304 from one indexed read; HEAD works; one line per version, a removed or purged version marked `yanked`; 404 for a crate with no published version |

A crate download `GET` on either kind is `307` to a presigned storage URL when
the registry's delivery mode is `redirect`, the crate is at least
`KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise it is streamed.
`HEAD`, `config.json` and the index are always streamed. See
[README.md](README.md#delivery-mode).

`HEAD` is answered on a hosted registry (headers only); a mirror answers it
405. Cargo itself sends only GET, PUT and DELETE.

Writes (hosted registries only; a mirror answers 405 after the permission
check):

| Request | Notes |
|---|---|
| `PUT api/v1/crates/new` | `cargo publish`. `<u32 LE metadata length><metadata JSON><u32 LE .crate length><.crate bytes>`. Needs the hosted-registry license. Success is `200` with `{"warnings":{"invalid_categories":[],"invalid_badges":[],"other":[]}}`; `other` lists a dependency on crates.io whose name the tenant's mirrors refuse because a hosted registry reserves or hosts it. `403` also when the registry is in strict mode and no reservation covers the name; `409` also when a mirror of the tenant already serves the crate and no override exists for it (the message names the mirror). |
| `DELETE api/v1/crates/{crate}/{version}/yank` | `cargo yank` (`cargo:delete`): sets the flag, `{"ok":true}`. Yanking a yanked version is also ok and changes nothing. 404 for a version that does not exist or that an administrator removed. |
| `PUT api/v1/crates/{crate}/{version}/unyank` | `cargo yank --undo` (`cargo:delete`). |
| `PUT`/`DELETE api/v1/crates/{crate}/owners` | `cargo owner --add`/`--remove`: 501, nothing changes; who may publish is managed with kurra's roles. |

Every write is audited with the registry, crate, version, actor and outcome,
including attempts that were refused (missing permission, no license, invalid
payload, a duplicate, an unknown version, an owner change). A yank or unyank
is recorded as `hosted.yank` / `hosted.unyank`.

## Admin API

Registries (`/api/v1/tenants/{tenantID}/registries`, with
`"ecosystem":"cargo"` and `"kind":"hosted"` or `"mirror"`) and upstream
credentials are managed through the shared registry API. Purging a removed
registry deletes its crate rows and its content under the registry's storage
prefix; the tombstones stay.

Cargo's protocol has no removal, so removing, restoring and purging hosted
content are admin routes under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name}`
(crate name in any spelling Cargo equates, version in any spelling of the
release). None is license-gated.

| Request | Permission | Notes |
|---|---|---|
| `DELETE .../{name}/{version}` | `cargo:delete` | Soft-removes one published version; 200 `{name, state, versions}`. 404 for an unknown registry, crate or published version; 409 for a mirror. |
| `DELETE .../{name}` | `cargo:delete` | Soft-removes every published version of the crate. |
| `POST .../{name}/{version}/restore` | `registries:admin` | Within the registry's `retention_days`; 409 when the version is not removed, past retention, or purged. |
| `POST .../{name}/{version}/purge` | `registries:hard_delete` | Deletes the content of a removed version and keeps a permanent tombstone; repeatable; 409 for a published version. |
| `POST .../{name}/purge` | `registries:hard_delete` | Purges every removed version of the crate; 409 while one is still published. |

See the [README](README.md#removal-restore-and-purge) for the semantics.

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared
with the other ecosystems; see the swagger for the full schemas and the
README's [Namespace and trust](README.md#namespace-and-trust) for the rules).
Crate names compare with `-` and `_` as one character and case folded.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves an exact crate name or a glob (`acme-*`). `409` when it overlaps an existing reservation of the organisation, covers a crate another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation), or is an exact name a mirror's upstream serves (unless `shadow_public_override: true`). The `201` body may carry `warnings`. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "cargo", "name": "serde"}`: records the override (who and when), idempotent. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=cargo` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=cargo&name=serde` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=cargo` | Lists the crate names ever published. |
| `DELETE` | `/ever-hosted?ecosystem=cargo&name=serde[&confirm=true]` | Releases a name: `204` when every version is purged (or with `confirm=true`), `409` otherwise. Works under a lapsed license. |
