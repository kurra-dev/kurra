# PyPI — API reference

## Wire protocol

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/pypi/simple/{name}/` | no | PEP 691 JSON simple-index document, live-proxied, file `url`s rewritten to `/pypi/files/{name}/...`. |
| `GET` | `/pypi/files/{name}/{path}` | yes | Cache-through file fetch. `path` captures the whole remaining hash-addressed path. |

## Admin API (shared, not PyPI-specific)

`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"pypi",
"scheme":"basic","username":"__token__","secret":"<pypi token>"}` (or
`"bearer"`/`"raw"` for a private index that expects something else) — see
`internal/credential`. No PyPI-specific admin routes.
