# PyPI: API reference

## Wire protocol

`{slug}` is the slug of one of the calling token's tenant's PyPI registries;
an unknown or removed slug is a 404.

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/pypi/{slug}/simple/{name}/` | no | Mirror: PEP 691 JSON simple-index document, live-proxied, file `url`s rewritten to `<base URL>/pypi/{slug}/files/{name}/...`. Hosted: PEP 691 JSON or PEP 503 HTML per `Accept`, built from the uploaded files; a project the registry doesn't have is a 404. A non-normalized name is redirected (301) to the normalized one. |
| `GET` | `/pypi/{slug}/files/{name}/{path}` | mirror: yes | Mirror: cache-through file fetch, `path` captures the whole remaining hash-addressed path. Hosted: a ready file by filename, or `<filename>.metadata` for a wheel's core metadata; anything else is a 404 and never a fetch from pypi.org. |
| `POST` | `/pypi/{slug}/legacy/` | n/a | Hosted only (a mirror answers 405): `twine upload`/`uv publish`, multipart per Warehouse's legacy upload API. Needs `pypi:publish` and the hosted-registry license. 200 on success and for the same file again; 400 for an invalid upload, a digest mismatch, different bytes under an existing filename, an existing sdist or a removed filename; 403 for a removed release or an unlicensed organization; 413 over the size limit; 503 with `Retry-After` while another upload of the file is in flight. |

There are no unprefixed `/pypi/simple/...`, `/pypi/files/...` or
`/pypi/legacy/` routes.

## Admin API

`DELETE /api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}`
soft-removes a release of a hosted registry (any spelling of the version):
204, 404 for an unknown registry or a release that isn't active, 409 for a
mirror. Needs `pypi:publish`; never license-gated.

Also shared, not PyPI-specific: the registries admin API
(`/api/v1/tenants/{tenant_id}/registries`) creates and removes registries,
and `/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"pypi",
"scheme":"basic","username":"__token__","secret":"<pypi token>"}` (or
`"bearer"`/`"raw"` for a private index that expects something else) sets the
outbound credential of the mirror. See `internal/credential`.
