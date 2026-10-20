# Terraform: API reference

The protocol routes below are served on a registry's own hostname,
`<slug>.<registry base domain>`, by the registry listener (see
[README.md](README.md#running-the-listener)); they are not routes of the API
host. The upload routes and the login endpoints are on the API host.

## Discovery

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/.well-known/terraform.json` | none | [Remote service discovery](https://developer.hashicorp.com/terraform/internals/remote-service-discovery) of this registry. `providers.v1` and `modules.v1` are root-relative; `login.v1` is absolute, on the console host (`KURRA_BASE_URL`), with a client id that names the registry. |

## Provider registry protocol

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET`, `HEAD` | `/terraform/providers/v1/{namespace}/{type}/versions` | Bearer, tenant of the registry | Hosted: the published versions with their protocols and platforms, with a strong `ETag` and `304` on `If-None-Match`. Mirror: live-proxied from the mirror's upstream, served stale when it is down, `GET` only; `403` for a namespace a hosted registry reserves. |
| `GET`, `HEAD` | `/terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}` | Bearer, tenant of the registry | Hosted: the platform's file name, `shasum`, the three download URLs and the signing key, `Cache-Control: no-store`. Mirror: live-proxied, `GET` only, `download_url`, `shasums_url` and `shasums_signature_url` rewritten to signed archive URLs. |
| `GET`, `HEAD` | `/terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{token}` | signed token | The platform zip. Hosted: served from the registry's storage with `ETag`, `Range` and conditional requests. Mirror: cache-through. `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the zip is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. |
| `GET`, `HEAD` | `/terraform/providers/v1/archive/{namespace}/{type}/{version}/shasums/{token}` | signed token | `SHA256SUMS`. Hosted: exactly as uploaded, with `ETag`, `Range` and conditional requests. Mirror: cache-through, `GET` only. |
| `GET`, `HEAD` | `/terraform/providers/v1/archive/{namespace}/{type}/{version}/signature/{token}` | signed token | The binary detached signature of `SHA256SUMS`. Same as `SHA256SUMS`. |

## Module registry protocol

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET`, `HEAD` | `/terraform/modules/v1/{namespace}/{name}/{system}/versions` | Bearer, tenant of the registry | Hosted: published versions in semantic version order, with a strong `ETag` and `304` on `If-None-Match`. Mirror: live-proxied, `GET` only. |
| `GET`, `HEAD` | `/terraform/modules/v1/{namespace}/{name}/{system}/{version}/download` | Bearer, tenant of the registry | `204` with the source in `X-Terraform-Get`. Hosted: always a root-relative archive URL with `archive=tar.gz` and `checksum=sha256:<digest>`. Mirror: always `204`, rewritten (with `archive=` and the upstream's `checksum=`) only if the source is a plain `http(s)` archive, otherwise passed through or, with `module_passthrough: block`, a `502`. |
| `GET`, `HEAD` | `/terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{token}` | signed token | The module archive, with `Content-Length`. Hosted: also `ETag` (the content's sha256), `Last-Modified`, `Accept-Ranges`, `Range`/`If-Range` and conditional requests. `GET` is `307` to a presigned storage URL under the same conditions as a provider zip; otherwise streamed. |

`SHA256SUMS` and its signature, the version lists, the discovery document and
every `HEAD` are always streamed. A redirect needs a valid download token: an
invalid one is `401`, never a redirect. See [README.md](README.md#delivery-mode).

A mirror answers in the same shape: `404` for a document the upstream does not
have, `403` for a reserved namespace, and `502` when the upstream is unavailable,
refuses kurra's credential, or the registry's credential cannot be resolved.

Errors from a hosted registry use the registry protocols' shape,
`{"errors": ["message"]}`: `401` with `WWW-Authenticate: Bearer realm="kurra"` for
a missing or invalid token, `404` for anything it does not hold (it never falls
through to an upstream), `403` for a token of another tenant, `405` with
`Allow: GET, HEAD` for a write method (audited on a hosted registry), `503` for a
store failure and `502` for an object that is missing from storage. A download token
that is missing, tampered with, expired, issued for another registry, tenant or
kind of file, or for an item other than the one the URL names is `401`.

## Upload (API host)

| Method | Path | Notes |
|---|---|---|
| `POST` | `/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules` | Multipart `namespace`, `name`, `system`, `version`, `archive`. `201` with `{ok, namespace, name, system, version}`; `400` invalid fields or archive, `403` missing the permission, not licensed, or strict mode is on and no reservation of the registry covers the namespace, `404` unknown registry, `409` version exists, was removed, is being uploaded (with `Retry-After`) or the registry is a mirror, `413` too large, `424` no storage bucket. Needs `terraform:publish`. |
| `POST` | `/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-providers` | Multipart `namespace`, `type`, `version`, `protocols`, `shasums`, `shasums_sig` and one `package` per platform. `201` with `{ok, namespace, type, version, platforms, warnings}`; the same errors as modules, with `400` for a checksum or signature that does not verify. Needs `terraform:publish` too: one permission gates all Terraform uploads. |

Every upload attempt, refused ones included, is audited. See
[Audit](README.md#audit).

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared with
the other ecosystems; see the swagger for the full schemas and the README's
[Namespace and trust](README.md#namespace-and-trust) for the rules). A
reservation is a whole namespace, compared case-insensitively. Names in the
ever-hosted record are `namespace/name/system` for a module and
`namespace/type` for a provider.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves a namespace. `409` when it is already reserved in the organisation or covers a namespace another hosted registry of the tenant holds content in (of any tenant, for an organization-wide reservation); `422` for an invalid namespace, or for `shadow_public_override` (which needs an exact name, and a namespace is never exact). The `201` body carries a `public_prefix` warning that the tenant's mirrors will refuse everything the namespace covers. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "terraform", "name": "acme/vpc/aws"}`: records and audits the override (who and when), idempotent. Uploads are not probed, so nothing reads it. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=terraform` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=terraform&name=acme/vpc/aws` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=terraform` | Lists the modules and providers ever uploaded. |
| `DELETE` | `/ever-hosted?ecosystem=terraform&name=acme/vpc/aws[&confirm=true]` | Releases a name: `204` when every version is purged (or with `confirm=true`), `409` otherwise. Works under a lapsed license. |

## Removal, restore and purge (API host)

The same actions exist for modules (`terraform-modules`) and providers
(`terraform-providers`), under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/`. None of them is
license-gated, and each is audited.

| Method | Path | Notes |
|---|---|---|
| `POST` | `.../terraform-modules/remove` | Remove one version (any spelling) or, with no `version`, every published version of a module: `404` on every route at once, tombstoned for good. Body `{"namespace", "name", "system", "version", "reason"}`. `terraform:delete`. `200` with `{name, state, versions}`; `400`, `403`, `404`, `409` (a mirror), `422`. The objects are kept until purged. |
| `POST` | `.../terraform-modules/restore` | Bring a removed version back within the registry's `retention_days` and clear its tombstone. `version` required. `registries:admin`. `409` when the version is not removed, past retention or purged. |
| `POST` | `.../terraform-modules/purge` | Delete the objects of a removed version (every removed version when no `version`); a permanent purged tombstone stays. `registries:hard_delete`; repeatable; allowed on a removed registry. `409` while a version is still published. |
| `POST` | `.../terraform-providers/remove` | As for modules (`terraform:delete`), with `{"namespace", "type", "version", "reason"}`. A version is removed with every platform. |
| `POST` | `.../terraform-providers/restore` | As for modules. |
| `POST` | `.../terraform-providers/purge` | As for modules; deletes the zips, `SHA256SUMS` and signature no other version references. |

Signing keys are registered with the generic registry signing-keys API
(`/api/v1/tenants/{tenant_id}/registries/{registry_id}/signing-keys`).

## `terraform login` / `tofu login` (API host)

| Method | Path | Auth | Notes |
|---|---|---|---|
| `GET` | `/oauth/terraform/authz` | none | Validates the request and `302`s into the web console's `/dashboard/terraform-authorize` screen. This endpoint *is* the login step: see [auth.md](auth.md). |
| `POST` | `/oauth/terraform/authorize` | session cookie (or bearer token) + CSRF header | Called by the web console's confirmation screen, never the CLI. Mints a signed authorization code for the caller's principal and returns `{"redirect_uri": "..."}`. When the client id names a registry, `403` unless the caller belongs to the registry's tenant and `404` if the host is not a Terraform registry. |
| `POST` | `/oauth/terraform/token` | authorization code, PKCE-verified | RFC 6749 §4.1.3 exchange; mints a brand-new `auth.Token`. Errors follow RFC 6749 §5.2's `{"error","error_description"}` shape. The client id must be the one the code was issued for. |

`/oauth/terraform/authorize` isn't part of the login.v1 spec: discovery never
advertises it; it's purely the JSON action the web console's own screen calls.
There is no `logout.v1` in discovery, and no dedicated revoke route for the token
this flow issues: it's an ordinary `auth.Token`, revoked the way any other is
(`DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}`).
