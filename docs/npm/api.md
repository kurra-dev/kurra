# npm — API reference

## Wire protocol

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/npm/{pkg}` | no | `pkg` with no `/-/` segment: the package metadata document, live-proxied from `registry.npmjs.org`, `dist.tarball` URLs rewritten to cachegate. |
| `GET` | `/npm/{pkg}/-/{file}` | yes | `pkg` containing `/-/`: the tarball itself, cache-through via `cache.Gateway`. |

`pkg` captures the whole remaining path (gin `*pkg` wildcard) — it's not
a single path segment, since a scoped package name (`@scope/name`)
contains its own `/`.

## Admin API (shared, not npm-specific)

Credential management is the one per-tenant knob npm has, under
`/api/v1/tenants/{tenantID}/credentials` — see `internal/credential` and
the architecture doc. `POST` with `{"ecosystem":"npm","scheme":"bearer",
"secret":"<npm token>"}` (role `admin`); `GET`/`DELETE` as usual (`read_only`
/ `admin`). No npm-specific admin routes exist beyond this.
