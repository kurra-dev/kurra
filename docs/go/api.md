# Go modules: API reference

## Wire protocol

Every route lives under a registry, `/go/{slug}/`. A hosted registry answers
from its uploaded modules; a mirror from its upstream.

| Method | Path | Mirror | Hosted |
|---|---|---|---|
| `GET`, `HEAD` | `/go/{slug}/{module}/@latest` | live-proxied, never stored, served stale if the upstream is down (no `HEAD`) | highest release, else prerelease, else newest pseudo-version |
| `GET`, `HEAD` | `/go/{slug}/{module}/@v/list` | live-proxied version list, same | ready tagged versions in semver order, retracted ones included |
| `GET`, `HEAD` | `/go/{slug}/{module}/@v/{version}.info` | a canonical version: cached, immutable once published; a version query (branch, commit id, prefix): live-proxied like `@latest`, never stored | from the database |
| `GET`, `HEAD` | `/go/{slug}/{module}/@v/{version}.mod` | cached | from the database |
| `GET`, `HEAD` | `/go/{slug}/{module}/@v/{version}.zip` | cached | streamed from storage by default (`307` in redirect mode, see below); `Range` supported |

| `GET` | `/go/{slug}/sumdb/{name}/supported`, `latest`, `lookup/{module}@{version}`, `tile/...` | `sum.golang.org` and `sum.golang.google.cn` proxied, no credential sent | `404` |

A zip `GET` on either kind is `307` to a presigned storage URL when the
registry's delivery mode is `redirect`, the zip is at least
`KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise it is streamed.
`HEAD`, `.info`, `.mod`, `list`, `@latest` and the checksum database are always
streamed. The storage public endpoint must use https, because the `go` command
refuses a redirect from https to http. See
[README.md](README.md#delivery-mode).

`{module}` captures the entire remaining path (gin `*module` wildcard), already
case-escaped by the `go` tool; `{version}` is escaped the same way. An unknown
or removed slug is a `404` (`registry not found`), and so is a malformed module
path or version. Errors are plain text, which `go` prints.

On a mirror, an upstream `404` or `410` is relayed as that status (a `GOPROXY`
list moves on to the next entry), a module path reserved by a hosted registry of
the organization or ever published to one by the tenant is a `403` on every
route above (also for cached content), and anything else the upstream does,
including refusing kurra's credential, or a credential that cannot be resolved,
is a `502`. `golang.org/toolchain` is never refused.

On a hosted registry a module or version it does not have is a `404` (so is a
branch or commit query, with a message saying that only uploaded versions are
served), a lookup failure or a storage failure a `502`. Every hosted response
has a strong `ETag` and `Cache-Control: private, no-cache`; `If-None-Match` and
`If-Modified-Since` answer `304`, `HEAD` answers the headers of the `GET`, and a
zip honours `Range` and `If-Range` (`206`, `416`). A `POST`, `PUT`, `PATCH` or
`DELETE` is a `405` (`Allow: GET, HEAD`) on a hosted registry and `Allow: GET`
on a mirror; a `HEAD` on a mirror is a `405`. A `401` carries
`WWW-Authenticate: Basic realm="kurra"`.

## Admin API

`POST /api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules`:
multipart form with `module` (the unescaped module path), `version` (canonical,
e.g. `v1.0.0`) and `zip` (the module source zip), and optionally `time` (an RFC
3339 commit time) and `allow_pseudo` (`true` to accept a pseudo-version). Needs
the `go:publish` permission and the hosted-registry license. Every
attempt is audited, refused ones with the reason. Responses use the shared
error envelope:

| Status | When |
|---|---|
| `201` | `{"ok": true, "module": ..., "version": ...}` |
| `400` | invalid module path, version, time or zip (the message names the reason); a pseudo-version without `allow_pseudo`; malformed multipart |
| `403` | tenant mismatch, missing permission, the organization is not licensed for hosted registries, or strict mode is on and no reservation of the registry covers the module path |
| `404` | the registry does not exist, is not a Go registry, or was removed |
| `409` | the version exists, was removed earlier, or another upload of it is in progress (`Retry-After`); or the registry is a mirror; or a mirror of the tenant already serves the module path and no override exists (the message names the mirror) |
| `413` | the zip (or a form field) is over the limit |
| `424` | the tenant has no storage bucket configured |

### Removal, restore and purge

Three more routes act on the content of a hosted Go registry. Each takes a JSON
body: `module` (the module path as the go command spells it), `version` (any
spelling of the release; required by restore, optional for the others, where
empty means every version of the module) and, for remove, `reason`. None of
them checks the license, and each is audited.

| Route | Permission | Result |
|---|---|---|
| `POST /api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules/remove` | `go:delete` | the version, or every published version, becomes `removed` |
| `POST /api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules/restore` | `registries:admin` | a removed version becomes `ready` again |
| `POST /api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules/purge` | `registries:hard_delete` | removed versions become `purged` and their zips are deleted |

Each answers `200` with `{"module", "state", "versions"}`, `state` being the
state the listed (canonical) versions are in now. Errors use the shared error
envelope:

| Status | When |
|---|---|
| `400` | the body is not valid JSON |
| `403` | tenant mismatch or missing permission |
| `404` | the registry does not exist, is not a Go registry or (except for purge) was removed; or the module or version does not exist, or is not published (a remove of a removed version) |
| `409` | the registry is a mirror; restore of a version that is not removed, past its retention or purged; purge of a version that is still published |
| `422` | `module` is not a valid module path, `version` is not a module version, or restore has no `version` |

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared with
the other ecosystems; see the swagger for the full schemas and the README's
[Namespace and trust](README.md#namespace-and-trust) for the rules). Reservations
are module path prefixes, and paths compare case-insensitively.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves a module path prefix (`example.com/acme`); `422` for a path whose first element has no dot, `golang.org/toolchain` and anything invalid. `409` when it overlaps an existing reservation of the organisation or covers a module another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation). The `201` body carries a `public_prefix` warning. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "go", "name": "example.com/pub/foo"}`: records the override (who and when), idempotent. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=go` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=go&name=example.com/pub/foo` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=go` | Lists the module paths ever uploaded. |
| `DELETE` | `/ever-hosted?ecosystem=go&name=example.com/pub/foo[&confirm=true]` | Releases a path: `204` when every version is purged (or with `confirm=true`), `409` otherwise. Works under a lapsed license. |

Registries themselves are managed with the shared registries API
(`/api/v1/tenants/{tenant_id}/registries`); upstream credentials of a mirror
with the upstream credentials API. See `docs/openapi`.
