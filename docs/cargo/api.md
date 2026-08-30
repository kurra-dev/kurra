# Cargo — API reference

## Wire protocol

All three shapes dispatch from one route, `GET /cargo/*path`:

| `path` matches | Cached? | Notes |
|---|---|---|
| `config.json` | no | Registry root config; `dl` rewritten, `auth-required` forced `true`. |
| `api/v1/crates/{crate}/{version}/download` | yes | Cache-through `.crate` download. |
| anything else (a sparse-index path, e.g. `li/bc/libc`) | no | Live-proxied per-crate index file; 404 if the path doesn't match the crate name's own computed index location. |

## Admin API (shared, not Cargo-specific)

`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"cargo",
"scheme":"raw","secret":"<token>"}` — see `internal/credential`. No
Cargo-specific admin routes.
