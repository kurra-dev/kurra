# npm — authentication and authorization

`withNpmAuth` requires `Authorization: Bearer <cachegate-token>` — npm's
own `_authToken` convention (what `.npmrc`'s `//registry/:_authToken=`
sends). Verified live against a real `npm install`/`npm publish`. The
read path (metadata + tarball, mirror or published) is gated purely by
token validity, matching every other ecosystem's fetch path. The write
path — `npm publish`/`unpublish`/`deprecate`/`dist-tag`
(`internal/api/npm_publish.go`) — additionally requires
`tenancy.RoleMember` or higher (`requireRole`, registered per-route in
`router.go`, unlike OCI push's manual `ociRequirePush` check — npm's
PUT/DELETE are their own routes, not a single wildcard shared with GET
the way OCI's is, so ordinary per-route middleware works here).

## Outbound credential

A tenant can configure an outbound credential for the `npm` ecosystem
(`internal/credential`, `Scheme:"bearer"` for a paid npm account's own
token) so cachegate's *upstream* fetch to `registry.npmjs.org` (or a
tenant's own configured private upstream — see README.md's
`npm_upstream_url`) is authenticated instead of anonymous. It's attached
on both the cached tarball path (`cache.Gateway`'s `fetchUpstream`, via
`registry.CredentialedAdapter`) and the live-proxied metadata path
(`FetchMetadataLive`, via `registry.MetadataAdapter`) — both resolve a
tenant's credential the same way (`Gateway.resolveCredential`), falling
back to anonymous on any lookup error or if none is configured. Only ever
applies to the mirror: a tenant's own published packages
(`internal/npmpackage`) have no upstream to authenticate against.

## Publish's own tenant scoping

There's no separate "who can publish to this package name" concept
beyond RBAC role — any `RoleMember`+ token for a tenant can publish,
unpublish, deprecate, or retag *any* package name under that tenant.
Tenant isolation itself is real (`internal/npmpackage.Store` scopes every
call by `tenantID`, and `serveNpmMetadata`/`serveNpmTarball` never look
at another tenant's published rows), but there's no per-package
ownership/ACL within one tenant the way npm's real `access` command
provides for team-scoped packages — see README.md's gaps list.
