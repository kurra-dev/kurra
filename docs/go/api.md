# Go modules: API reference

## Wire protocol

Every route lives under a registry, `/go/{slug}/`. A hosted registry answers
from its uploaded modules; a mirror from its upstream.

| Method | Path | Mirror | Hosted |
|---|---|---|---|
| `GET` | `/go/{slug}/{module}/@latest` | live-proxied, never stored, served stale if the upstream is down | highest release of the ready versions |
| `GET` | `/go/{slug}/{module}/@v/list` | live-proxied version list, same | ready versions in semver order |
| `GET` | `/go/{slug}/{module}/@v/{version}.info` | cached, immutable once published | from the database |
| `GET` | `/go/{slug}/{module}/@v/{version}.mod` | cached | from the database |
| `GET` | `/go/{slug}/{module}/@v/{version}.zip` | cached | streamed from storage |
| `GET` | `/go/{slug}/sumdb/{name}/supported`, `latest`, `lookup/{module}@{version}`, `tile/...` | `sum.golang.org` and `sum.golang.google.cn` proxied, no credential sent | `404` |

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

On a hosted registry a module or version it does not have is a `404`, a lookup
failure or a storage failure a `502`.

## Admin API

`POST /api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules`:
multipart form with `module` (the unescaped module path), `version` (canonical,
e.g. `v1.0.0`) and `zip` (the module source zip). Needs the `go_modules:write`
permission and the hosted-registry license. Responses use the shared error
envelope:

| Status | When |
|---|---|
| `201` | `{"ok": true, "module": ..., "version": ...}` |
| `400` | invalid module path, version or zip (the message names the reason); malformed multipart |
| `403` | tenant mismatch, missing permission, or the organization is not licensed for hosted registries |
| `404` | the registry does not exist, is not a Go registry, or was removed |
| `409` | the version exists, was removed earlier, or another upload of it is in progress (`Retry-After`); or the registry is a mirror |
| `413` | the zip (or a form field) is over the limit |
| `424` | the tenant has no storage bucket configured |

Registries themselves are managed with the shared registries API
(`/api/v1/tenants/{tenant_id}/registries`); upstream credentials of a mirror
with the upstream credentials API. See `docs/openapi`.
