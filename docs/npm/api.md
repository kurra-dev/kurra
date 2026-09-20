# npm — API reference

## Wire protocol

| Method | Path | Notes |
|---|---|---|
| `GET` | `/npm/{pkg}` | `pkg` with no `/-/` segment: a tenant's own published packument if one exists by this name, else the mirror's metadata document (live-proxied, `dist.tarball` rewritten to kurra). |
| `GET` | `/npm/{pkg}/-/{file}` | `pkg` containing `/-/`: the tarball — from a tenant's own published package if one exists, else cache-through via `cache.Gateway`. |
| `GET` | `/npm/-/package/{pkg}/dist-tags` | `npm dist-tag ls` — the package's dist-tags map. Published packages only. |
| `PUT` | `/npm/{pkg}` | `npm publish` (payload has a new `_attachments` tarball) or `npm deprecate` (it doesn't — see README.md's unpublish-protocol section). |
| `PUT` | `/npm/-/package/{pkg}/dist-tags/{tag}` | `npm dist-tag add` — body is the target version as a bare JSON string, e.g. `"1.0.0"`. |
| `DELETE` | `/npm/{pkg}/-rev/{rev}` | `npm unpublish {pkg}` (whole package) or the last-remaining-version case of `npm unpublish {pkg}@{version}` — see README.md. `rev` isn't validated (`npmFakeRev`). |
| `DELETE` | `/npm/{pkg}/-/{file}/-rev/{rev}` | The tarball-attachment DELETE npm CLI sends as part of unpublish — always acknowledged, never looked up (the version is already gone by the time this arrives). |
| `DELETE` | `/npm/-/package/{pkg}/dist-tags/{tag}` | `npm dist-tag rm`. |
| `POST` | `/npm/-/npm/v1/security/advisories/bulk` | `npm audit`'s bulk advisory lookup — live-proxied, no cache yet. |
| `POST` | `/npm/-/npm/v1/security/audits/quick` | `npm audit`'s quick audit — live-proxied, no cache yet. |

`pkg` captures the whole remaining path (gin `*pkg` wildcard) — it's not
a single path segment, since a scoped package name (`@scope/name`)
contains its own `/`. For the write routes, where `pkg` has *more* path
after it (dist-tags, `-rev`), a scoped package's own `/` is
percent-encoded by real npm tooling (`%40scope%2fname`) to keep it one
segment, distinct from what follows — `url.PathUnescape` recovers it
server-side. A bare `GET .../{pkg}` packument fetch has nothing after it,
so it never needs this.

Every write route requires `tenancy.RoleMember` or higher
(`requireRole`) — npm's read path stays gated purely by token validity,
matching every other ecosystem's fetch path.

## Admin API (shared, not npm-specific)

Credential management and the private-upstream setting are the two
per-tenant knobs npm has:

- Credentials: `/api/v1/tenants/{tenantID}/credentials` — see
  `internal/credential`. `POST` with
  `{"ecosystem":"npm","scheme":"bearer","secret":"<npm token>"}` (role
  `admin`); `GET`/`DELETE` as usual (`read_only`/`admin`).
- Private upstream: `npm_upstream_url` on a tenant's (or organization's)
  settings, through the existing tenant/org settings endpoints — no
  npm-specific admin route. See README.md — this is the same "New
  settings key" pattern every per-tenant knob in this codebase uses.
- Advisory-driven quarantine (enterprise-only, opt-in): the same generic
  tenant/org settings endpoints set `npm_advisory_quarantine_enabled` /
  `npm_advisory_quarantine_severity` / `npm_advisory_block_severity` — no
  dedicated write route. See README.md's "Advisory-driven quarantine"
  section for what each key means.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/api/v1/tenants/{tenant_id}/security/advisory-quarantine` | Lists the tenant's current auto-quarantine/block verdicts (`enterprise/advisoryquarantine`) — why a version is held back. Gated `governance:read` (the same permission `enterprise/artifactgovernance`'s manual-override list uses). Enterprise-only. |

No npm-specific admin routes exist beyond this — a tenant's published
packages have no separate CRUD surface; they're managed entirely through
the `/npm/` protocol routes above, the same way a tenant manages them on
a real npm registry.
