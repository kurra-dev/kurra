# npm: authentication and authorization

`withNpmAuth` requires `Authorization: Bearer <kurra-token>`: npm's
own `_authToken` convention (what `.npmrc`'s `//registry/:_authToken=`
sends). Verified live against a real `npm install`/`npm publish`. The
read path (metadata + tarball, mirror or hosted) is gated purely by
token validity, matching every other ecosystem's fetch path. The write
path, `npm publish`/`unpublish`/`deprecate`/`dist-tag`
(`internal/npmhosted`), additionally requires the `npm:publish`
permission. After authentication, `api.ResolveRegistry` maps the `slug` in
`/npm/{slug}/...` to one of the token's own tenant's registries (an unknown
or removed slug is a 404, the same for another tenant's slug) and checks the
permission the method needs: `npm:publish` for PUT and DELETE, none for GET,
and none beyond the token for the `npm audit` POST, which only reads.

## Outbound credential

A tenant can configure an outbound credential for the `npm` ecosystem
(`internal/credential`, `Scheme:"bearer"` for a paid npm account's own
token) so kurra's *upstream* fetch to `registry.npmjs.org` (or a
tenant's own configured private upstream; see README.md's
`npm_upstream_url`) is authenticated instead of anonymous. It's attached
on both the cached tarball path (`cache.Gateway`'s `fetchUpstream`, via
`registry.CredentialedAdapter`) and the live-proxied metadata path
(`FetchMetadataLive`, via `registry.MetadataAdapter`). Both resolve a
tenant's credential the same way (`Gateway.resolveCredential`), falling
back to anonymous on any lookup error or if none is configured. Only ever
applies to the mirror: a hosted registry's packages
(`internal/npmpackage`) have no upstream to authenticate against.

## Publish's own scoping

There's no separate "who can publish to this package name" concept
beyond the `npm:publish` permission: any token holding it can publish,
unpublish, deprecate, or retag *any* package name in any hosted registry of
its tenant. Tenant and registry isolation are real (`internal/npmpackage.Store`
scopes every call by tenant and registry id, and the hosted handlers never
look at another registry's rows), but there's no per-package
ownership/ACL within one registry the way npm's real `access` command
provides for team-scoped packages. See README.md's gaps list.
