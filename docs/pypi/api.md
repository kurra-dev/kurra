# PyPI: API reference

## Wire protocol

`{slug}` is the slug of one of the calling token's tenant's PyPI registries;
an unknown or removed slug is a 404.

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/pypi/{slug}/simple/{name}/` | no | Mirror: the upstream's project page, live-proxied (stale when the upstream is down), as PEP 691 JSON, `application/vnd.pypi.simple.v1+html` or `text/html` per `Accept` (q-values; JSON by default; 406 when none is acceptable; `Vary: Accept`), converted when the upstream offers only the other form; file `url`s rewritten to `<base URL>/pypi/{slug}/files/{name}/<scheme>/<host>/<path>`. A name reserved by a hosted registry is a 403 (plain text), a failed reservation lookup a 502. Hosted: PEP 691 JSON or PEP 503 HTML per `Accept`, built from the uploaded files; a project the registry doesn't have is a 404. A non-normalized name is redirected (301) to the normalized one. Hosted responses carry `Cache-Control: private, no-cache` and a strong per-representation ETag that changes on every write (`If-None-Match` is a 304); a project whose releases were all removed is a 200 with empty `files` and `versions`; each file has `size`, `upload-time`, `requires-python`, `core-metadata`, `yanked` and, when its upload carried attestations, `provenance`. `HEAD` is supported on hosted registries (a mirror answers 405). |
| `GET` | `/pypi/{slug}/simple/` | no | Hosted: the registry's projects (PEP 691 `projects`, or HTML), same negotiation, ETag and 304; a mirror answers 404. |
| `GET` | `/pypi/{slug}/integrity/{name}/{version}/{filename}/provenance` | no | Hosted: the PEP 740 provenance object (`application/vnd.pypi.integrity.v1+json`) holding the attestations the file's upload carried; 404 when it has none, was removed, or the version isn't its release, and on a mirror. Strong ETag. |
| `GET` | `/pypi/{slug}/files/{name}/{path}` | mirror: yes | Mirror: cache-through file fetch (also `<file>.metadata` and `<file>.asc`); `path` is `<scheme>/<host>/<path on that host>`, fetched only when the project's own index lists that exact url (`.metadata` when advertised, `.asc` when `gpg-sig`; else 404), and only when the file name belongs to `{name}` and states a readable version (else 404); a reserved name, or a blocked or reputation-flagged project the file name can also mean, is refused (403/451), also for cached files. Hosted: a ready file (yanked or not) by filename, or `<filename>.metadata` for a wheel's core metadata; anything else is a 404 and never a fetch from pypi.org. Hosted files support `HEAD`, `Content-Length`, a strong ETag (the sha256, 304 on `If-None-Match`), `Accept-Ranges: bytes` and `Range`/`If-Range` (206, 416). A wheel or sdist `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the file is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. `HEAD`, `.metadata`, `.asc` and provenance are always streamed. A hosted file's `.metadata` and provenance are checked against the blocklist like the file (`451` when blocked, `503` when the check cannot run and the tenant refuses in that case). |
| `POST` | `/pypi/{slug}/legacy/` | n/a | Hosted only (a mirror answers 405): `twine upload`/`uv publish`, multipart per Warehouse's legacy upload API. Needs `pypi:publish` and the hosted-registry license. 200 on success and for the same file again; 400 for an invalid upload, a digest mismatch, different bytes under an existing filename, an existing sdist or a removed filename; 403 for a removed release, an unlicensed organization, or a registry in strict mode with no reservation covering the project; 409 when a mirror of the tenant already serves the project and no override exists for it (the plain-text body names the mirror); 413 over the size limit; 503 with `Retry-After` while another upload of the file is in flight. |

There are no unprefixed `/pypi/simple/...`, `/pypi/files/...` or
`/pypi/legacy/` routes.

## Admin API

`DELETE /api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}`
soft-removes a release of a hosted registry (any spelling of the version):
204, 404 for an unknown registry or a release that isn't active, 409 for a
mirror. `DELETE .../{name}` removes every active release of the project and
`DELETE .../{name}/files/{filename}` removes one file (its filename can never
be uploaded again). Need `pypi:delete`, which `pypi:publish` does not
imply; never license-gated.

`POST .../{name}/{version}/restore` and `POST .../{name}/files/{filename}/restore`
bring removed content back within the registry's `retention_days` (needs
`registries:admin`); `POST .../{name}/{version}/purge`, `POST .../{name}/purge`
and `POST .../{name}/files/{filename}/purge` delete removed content for good
and keep a permanent tombstone (needs `registries:hard_delete`). They answer
200 with `{name, state, versions, files}`, 404 for an unknown registry or
content, 409 for a mirror, for content in the wrong state, after retention or
after a purge (restore), or when a project still has an active release
(project purge). Never license-gated. See the README for the semantics.

`POST .../pypi-packages/{name}/{version}/yank` (optional body
`{"reason": "..."}`, at most 1024 bytes) sets PEP 592's yank flag on the
release and `POST .../unyank` clears it: the files stay listed (with
`yanked`) and downloadable, nothing is tombstoned or purged. Both answer 200
with `{name, version, yanked, reason}`, 404 for an unknown registry or a
release that isn't active, 409 for a mirror, 422 for a bad reason. Both
need `pypi:delete`, not `pypi:publish`; never license-gated.

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared
with the other ecosystems; see the swagger for the full schemas, and the
README's "Namespace and trust" for the rules). Names are PEP 503 normalized.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves an exact name or a glob. `409` when it overlaps an existing reservation of the organisation, covers a project another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation), or is an exact name a mirror's upstream serves (unless `shadow_public_override: true`). The `201` body may carry `warnings`. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "pypi", "name": "requests"}`: records the override (who and when), idempotent. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=pypi` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=pypi&name=requests` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=pypi` | Lists the names ever uploaded. |
| `DELETE` | `/ever-hosted?ecosystem=pypi&name=requests[&confirm=true]` | Releases a name: `204` when every file is purged (or with `confirm=true`), `409` otherwise. |

A hosted registry's `settings` take one key, `attestations`: `ignore`,
`accept` (default) or `require-valid`; see the README. Set it on create or
with `PATCH /api/v1/tenants/{tenant_id}/registries/{registry_id}` (422 for any
other key or value).

Also shared, not PyPI-specific: the registries admin API
(`/api/v1/tenants/{tenant_id}/registries`) creates and removes registries,
and the upstream credentials API (`/api/v1/tenants/{tenant_id}/upstream-credentials`)
with `{"scheme":"basic","username":"__token__","secret":"<pypi token>"}` (or
`"bearer"`/`"raw"` for a private index that expects something else) and
`"allowed_upstreams":["<index url>"]` (required: the URL prefixes the credential
may be sent to), which a mirror references by `upstream_credential_id`. See
`internal/upstreamcred`.
