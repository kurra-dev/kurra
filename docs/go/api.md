# Go modules — API reference

## Wire protocol

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/go/{module}/@latest` | no | Live-proxied — mutable, new versions publish over time. |
| `GET` | `/go/{module}/@v/list` | no | Live-proxied version list. |
| `GET` | `/go/{module}/@v/{version}.info` | yes | Immutable once published. |
| `GET` | `/go/{module}/@v/{version}.mod` | yes | Immutable once published. |
| `GET` | `/go/{module}/@v/{version}.zip` | yes | Immutable once published. |

`{module}` captures the entire remaining path (gin `*module` wildcard),
already case-escaped by the `go` tool.

## Admin API (shared, not Go-specific)

`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"go",
"scheme":"bearer","secret":"<token>"}` — see `internal/credential`. No
Go-specific admin routes.
