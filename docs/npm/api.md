# npm: API reference

## Wire protocol

| Method | Path | Notes |
|---|---|---|
Every path is under `/npm/{slug}/`, where `slug` names one of the calling
token's tenant's npm registries. An unknown or removed slug is a 404
`{"error": "registry not found"}`. A hosted registry answers from what was
published to it (a miss is a 404, never a fetch from a public registry); a
mirror registry proxies the upstream of its registry row and cannot be
written to (PUT and DELETE answer 405). A mirror answers 403
`{"error": "package \"<name>\" is reserved by a hosted registry and is not
served by mirror registries"}` for a name a hosted registry reserves or the
tenant has ever published, on every route below that names a package, even
if the mirror cached it earlier.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/npm/{slug}/{pkg}` | `pkg` with no `/-/` segment: the packument. Hosted: built from the registry's own packages. Mirror: the upstream's metadata document (live-proxied, `dist.tarball` rewritten to `<base URL>/npm/{slug}/...`). |
| `GET` | `/npm/{slug}/{name}/{version}` | Mirror: one version's document from the upstream (top-level `dist.tarball` rewritten). Any other path shape is a 404. |
| `GET` | `/npm/{slug}/{pkg}/-/{file}` | `pkg` containing `/-/`: the tarball. Hosted: from the registry's storage prefix. Mirror: cache-through via `cache.Gateway`, stored under the registry's own prefix. |
| `GET` | `/npm/{slug}/-/package/{pkg}/dist-tags` | `npm dist-tag ls`: the package's dist-tags map. Hosted registries only. |
| `PUT` | `/npm/{slug}/{pkg}` | `npm publish` (payload has a new `_attachments` tarball) or `npm deprecate` (it doesn't; see README.md's unpublish-protocol section). Hosted only. |
| `PUT` | `/npm/{slug}/-/package/{pkg}/dist-tags/{tag}` | `npm dist-tag add`: body is the target version as a bare JSON string, e.g. `"1.0.0"`. |
| `DELETE` | `/npm/{slug}/{pkg}/-rev/{rev}` | `npm unpublish {pkg}` (whole package) or the last-remaining-version case of `npm unpublish {pkg}@{version}`. See README.md. `rev` isn't validated (`npmFakeRev`). |
| `DELETE` | `/npm/{slug}/{pkg}/-/{file}/-rev/{rev}` | The tarball-attachment DELETE npm CLI sends as part of unpublish: always acknowledged, never looked up (the version is already gone by the time this arrives). |
| `DELETE` | `/npm/{slug}/-/package/{pkg}/dist-tags/{tag}` | `npm dist-tag rm`. |
| `POST` | `/npm/{slug}/-/npm/v1/security/advisories/bulk` | `npm audit`'s bulk advisory lookup, through the shared advisory cache (a mirror of `registry.npmjs.org`) or live-proxied to the mirror's own upstream with its credential. Names hosted in the tenant, reserved by a hosted registry or ever published are removed before anything leaves kurra and get no advisories; a hosted registry answers `{}` locally. |
| `POST` | `/npm/{slug}/-/npm/v1/security/audits/quick` | `npm audit`'s quick audit, same handling (the root project's name is removed too when reserved). |

Errors on these routes use npm's `{"error": "..."}` body.

`pkg` captures the whole remaining path (gin `*pkg` wildcard): it's not
a single path segment, since a scoped package name (`@scope/name`)
contains its own `/`. For the write routes, where `pkg` has *more* path
after it (dist-tags, `-rev`), a scoped package's own `/` is
percent-encoded by real npm tooling (`%40scope%2fname`) to keep it one
segment, distinct from what follows. `url.PathUnescape` recovers it
server-side. A bare `GET .../{pkg}` packument fetch has nothing after it,
so it never needs this.

Every PUT and DELETE route requires the `npm:publish` permission, checked
when the registry is resolved: npm's read path (and `npm audit`'s POST) stay
gated purely by token validity, matching every other ecosystem's fetch path.

## Admin API (shared, not npm-specific)

A mirror's upstream and credential are fields of its registry:

- Upstream: `upstream_url` of a mirror registry, set through
  `/api/v1/tenants/{tenant_id}/registries` (validated against the
  organisation's private-network allowlist).
- Credential: `upstream_credential_id` of that registry, naming a credential
  created with `/api/v1/tenants/{tenant_id}/upstream-credentials` (`basic`,
  `bearer` or `raw` scheme; the secret is never returned). One credential can
  be shared by several mirrors. A mirror with no credential fetches
  anonymously, which only suits a public upstream.
- Advisory-driven quarantine (enterprise-only, opt-in): the same generic
  tenant/org settings endpoints set `npm_advisory_quarantine_enabled` /
  `npm_advisory_quarantine_severity` / `npm_advisory_block_severity`: no
  dedicated write route. See README.md's "Advisory-driven quarantine"
  section for what each key means.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/api/v1/tenants/{tenant_id}/security/advisory-quarantine` | Lists the tenant's current auto-quarantine/block verdicts (`enterprise/advisoryquarantine`): why a version is held back. Gated `governance:read` (the same permission `enterprise/artifactgovernance`'s manual-override list uses). Enterprise-only. |

The registries themselves (create a hosted registry, list, remove) are
managed through the shared registries admin API,
`/api/v1/tenants/{tenant_id}/registries`. A registry's published packages
have no separate CRUD surface; they're managed entirely through the
`/npm/{slug}/` protocol routes above, the same way a tenant manages them on
a real npm registry.
