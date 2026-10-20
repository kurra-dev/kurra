# npm: API reference

## Wire protocol

| Method | Path | Notes |
|---|---|---|
Every path is under `/npm/{slug}/`, where `slug` names one of the calling
token's tenant's npm registries. An unknown or removed slug is a 404
`{"error": "registry not found"}`. A hosted registry answers from what was
published to it (a miss is a 404, never a fetch from a public registry); a
mirror registry proxies the upstream of its registry row and cannot be
written to (PUT and DELETE answer 405). A mirror answers 403
`{"error": "package \"<name>\" is reserved by a hosted registry and is not
served by mirror registries"}` for a name a hosted registry reserves or the
tenant has ever published, on every route below that names a package, even
if the mirror cached it earlier.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/npm/{slug}/{pkg}` | `pkg` with no `/-/` segment: the packument. Hosted: built from the registry's ready versions (see README.md's "Hosted metadata"); `Accept: application/vnd.npm.install-v1+json` gets the abbreviated install document, anything else the full one, `Vary: Accept`, an `ETag` and `304` on a matching `If-None-Match`. Mirror: the upstream's metadata document (live-proxied, `dist.tarball` rewritten to `<base URL>/npm/{slug}/...`). |
| `GET` | `/npm/{slug}/{name}/{version}` | One version's document. Hosted: the version, or a dist-tag naming one (`.../latest`); `404` JSON error otherwise. Mirror: from the upstream (top-level `dist.tarball` rewritten). Any other path shape is a 404. |
| `GET` | `/npm/{slug}/-/ping` | `npm ping`. Hosted: `200 {}`. Mirror: proxied to the upstream; it is the only `-/` path a mirror forwards, any other is a `404` that never reaches the upstream. |
| `GET` | `/npm/{slug}/-/whoami` | `npm whoami`: `{"username": ...}` for the kurra token in use (the user's login or display name, else `user:<id>` or `token:<id>`), on hosted registries and mirrors alike; a mirror never reports its upstream credential's identity. |
| `GET` | `/npm/{slug}/-/package/{pkg}/visibility` | What `npm publish --provenance` reads: `{"public": true}` for every name of a hosted registry, published or not. |
| `GET` | `/npm/{slug}/{pkg}/-/{file}` | `pkg` containing `/-/`: the tarball. Hosted: from the registry's storage prefix. Mirror: cache-through via `cache.Gateway`, stored under the registry's own prefix. `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the tarball is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. `HEAD` is always streamed. |
| `GET` | `/npm/{slug}/-/package/{pkg}/dist-tags` | `npm dist-tag ls`: the package's dist-tags map. Hosted registries only. |
| `GET` | `/npm/{slug}/{pkg}?write=true` | The full packument with `_rev` whatever `Accept` says; what `npm unpublish`, `deprecate` and `owner` read before they write. |
| `PUT` | `/npm/{slug}/{pkg}` | `npm publish` (body has `_attachments`; `201`) or `npm deprecate` (body has `versions` and the packument's current `_rev`, no attachment; compare-and-swap, `409` if stale). Body with `users` (`npm star`) is `501`. Hosted only; see README.md's "Write classification". |
| `PUT` | `/npm/{slug}/{pkg}/-rev/{rev}` | `npm unpublish {pkg}@{version}` with other versions left: the packument minus exactly that version, at the current `rev` (`409` for a stale `rev`, for more or fewer than one missing version, or for a version the registry doesn't have; needs `npm:delete`). A body with only `maintainers` (`npm owner add/rm`) or `users` is `501` and changes nothing. |
| `PUT` | `/npm/{slug}/-/package/{pkg}/dist-tags/{tag}` | `npm dist-tag add`: body is the target version as a bare JSON string, e.g. `"1.0.0"`. |
| `DELETE` | `/npm/{slug}/{pkg}/-rev/{rev}` | `npm unpublish {pkg}` (whole package) at the current `rev` (`409` if stale; needs `npm:delete`). Soft removal: see README.md's "Removal, restore and purge". |
| `DELETE` | `/npm/{slug}/{pkg}/-/{file}/-rev/{rev}` | The tarball-attachment DELETE npm CLI sends as part of a version unpublish: acknowledged, removes nothing (the version is already gone by the time this arrives); needs `npm:delete`. Only the `/-/{file}/-rev/{rev}` tail is read, since npm may cut the prefix by the wrong length. |
| `GET` | `/npm/{slug}/-/user/org.couchdb.user:{name}` | The first request of `npm owner add/rm`: `400` with the not-supported message (hosted only). |
| `POST` | `/npm/{slug}/-/package/{pkg}/access`, `/npm/{slug}/-/stage/package/{pkg}`; `PUT`/`DELETE` `/npm/{slug}/-/team/...` | `npm access`, `npm stage`: `501`, nothing changed (needs a write permission, hosted only). |
| `DELETE` | `/npm/{slug}/-/package/{pkg}/dist-tags/{tag}` | `npm dist-tag rm`. |
| `POST` | `/npm/{slug}/-/npm/v1/security/advisories/bulk` | `npm audit`'s bulk advisory lookup, through the shared advisory cache (a mirror of `registry.npmjs.org`) or live-proxied to the mirror's own upstream with its credential. Names hosted in the tenant, reserved by a hosted registry or ever published are removed before anything leaves kurra and get no advisories; a hosted registry answers `{}` locally. |
| `POST` | `/npm/{slug}/-/npm/v1/security/audits/quick` | `npm audit`'s quick audit, same handling (the root project's name is removed too when reserved). |

Errors on these routes use npm's `{"error": "..."}` body.

`pkg` captures the whole remaining path (gin `*pkg` wildcard): it's not
a single path segment, since a scoped package name (`@scope/name`)
contains its own `/`. For the write routes, where `pkg` has *more* path
after it (dist-tags, `-rev`), a scoped package's own `/` is
percent-encoded by real npm tooling (`%40scope%2fname`) to keep it one
segment, distinct from what follows. `url.PathUnescape` recovers it
server-side. A bare `GET .../{pkg}` packument fetch has nothing after it,
so it never needs this.

Publish, deprecate and dist-tag writes require `npm:publish`; unpublishing a
version or a package, and the tarball acknowledgement, require
`npm:delete`. The hosted handler checks the permission after classifying
the request (see README.md's "Write classification"), answering `403` with a
JSON `error` that names the missing permission. npm's read path (and
`npm audit`'s POST) stay gated purely by token validity, matching every other
ecosystem's fetch path.

A publish is also refused, with a JSON `error` the client prints, when:

| Status | When |
|---|---|
| `403` (`forbidden`) | The registry is in strict mode and no reservation of it covers the name. |
| `409` (`conflict`) | A mirror of the tenant already serves the name publicly and no `shadow_public_override` exists for it (or the mirror's upstream could not be asked and kurra's cache holds a record of the name). The message names the mirror. |

A successful publish may carry `"warnings"` (guardrail warnings, see
README.md's "Namespace and trust"); the client ignores them.

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared
with the other ecosystems; see the swagger for the full schemas):

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves a scope, name or glob. `409` when it overlaps an existing reservation of the organisation, covers a package another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation), or is an exact name a mirror's upstream serves (unless `shadow_public_override: true`). The `201` body may carry `warnings`. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "npm", "name": "left-pad"}`: records the override (who and when), idempotent. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=npm` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=npm&name=left-pad` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=npm` | Lists the names ever published. |
| `DELETE` | `/ever-hosted?ecosystem=npm&name=left-pad[&confirm=true]` | Releases a name: `204` when every version is purged (or with `confirm=true`), `409` otherwise. |

## Removal admin API (hosted registries)

Under `/api/v1/tenants/{tenant_id}/registries/{registry_id}/npm/`, next to the
registry's own `restore` and `purge`. The body is JSON `{"name": "@scope/pkg",
"version": "1.0.0", "reason": "..."}`; `version` is any spelling of the
release (`1.0.0`, `v1.0.0`, `1.0.0+build` are one) and optional for `remove`
and `purge`, which then act on the whole package. The answer is `{"name",
"state", "versions", "dist_tags"}`. None of them is license-gated.

| Method | Path | Needs | What it does |
|---|---|---|---|
| `POST` | `.../npm/remove` | `npm:delete` | Soft-removes a version or the whole package (`404` if there is no ready version). |
| `POST` | `.../npm/restore` | `registries:admin` | Restores a removed version inside the registry's retention (`409` past retention, after a purge, or if it is not removed). `version` is required. |
| `POST` | `.../npm/purge` | `registries:hard_delete` | Deletes the tarball of removed content and marks it purged (`409` for a ready version). Allowed on a removed registry. |

Errors: `403` for a missing permission or another tenant's path, `404` for an
unknown registry (including another tenant's) or package, `409` for a mirror
or a state conflict, `422` for an invalid name or a missing version, in the
shared error envelope.

## Admin API (shared, not npm-specific)

A mirror's upstream and credential are fields of its registry:

- Upstream: `upstream_url` of a mirror registry, set through
  `/api/v1/tenants/{tenant_id}/registries` (validated against the
  organisation's private-network allowlist).
- Credential: `upstream_credential_id` of that registry, naming a credential
  created with `/api/v1/tenants/{tenant_id}/upstream-credentials` (`basic`,
  `bearer` or `raw` scheme; the secret is never returned). A credential is
  created with `allowed_upstreams`, the URL prefixes it may be sent to, and a
  mirror can reference it only when its `upstream_url` is at or below one.
  One credential can be shared by several mirrors. A mirror with no credential fetches
  anonymously, which only suits a public upstream.
- Advisory-driven blocking (enterprise-only, opt-in): the same generic
  tenant/org settings endpoints set `advisory_block_enabled` /
  `advisory_block_severity` (plus `advisory_block_first_pull` and
  `advisory_fail_closed`), one set that applies to every advisory source:
  no dedicated write route. See README.md's "Advisory-driven blocking"
  section for what each key means.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/api/v1/tenants/{tenant_id}/security/advisory-verdicts` | Lists the tenant's current automatic advisory block verdicts (`enterprise/advisoryblock`): why a version is blocked. Gated `governance:read` (the same permission `enterprise/artifactgovernance`'s manual-override list uses). Enterprise-only. |

The registries themselves (create a hosted registry, list, remove) are
managed through the shared registries admin API,
`/api/v1/tenants/{tenant_id}/registries`. A registry's published packages
have no separate CRUD surface; they're managed entirely through the
`/npm/{slug}/` protocol routes above, the same way a tenant manages them on
a real npm registry.
