# npm: authentication and authorization

`withNpmAuth` requires `Authorization: Bearer <kurra-token>`: npm's
own `_authToken` convention (what `.npmrc`'s `//registry/:_authToken=`
sends). Verified live against a real `npm install`/`npm publish`. The
read path (metadata + tarball, mirror or hosted) is gated purely by
token validity, matching every other ecosystem's fetch path. The write
path, `npm publish`/`unpublish`/`deprecate`/`dist-tag`
(`internal/npmhosted`), additionally requires a write permission:
`npm:publish` for publish, deprecate and dist-tag, and `npm:unpublish` for
removing a version or a package (and the tarball acknowledgement that follows
a version unpublish). `npm:unpublish` is not implied by `npm:publish`, so CI
publish tokens cannot remove content; a token without it gets a `403` whose
JSON `error` names the permission. After authentication,
`api.ResolveRegistry` maps the `slug` in `/npm/{slug}/...` to one of the
token's own tenant's registries (an unknown or removed slug is a 404, the
same for another tenant's slug). It checks no permission for npm's PUT and
DELETE routes, because which one applies depends on what the request turns
out to do (see README.md's "Write classification"), and the hosted handler
checks it before acting; a mirror answers 405 to a token that may write and
403 to one that may not. GET needs none, and neither does the `npm audit`
POST, which only reads.

## Outbound credential

A mirror registry can reference a shared upstream credential
(`upstream_credential_id`, an `internal/upstreamcred` object: `bearer` for an
npm account's token, `basic` or `raw`) so kurra's *upstream* fetch is
authenticated instead of anonymous. It's attached on the cached tarball path
(`cache.Gateway`'s `fetchUpstream`, via `registry.CredentialedAdapter`), the
live-proxied metadata and per-version path (`FetchMetadataLive`, via
`registry.MetadataAdapter`) and the live audit proxy. All resolve the
credential the same way (`Gateway.ResolveCredential`, for the caller's own
tenant): no credential configured is an anonymous fetch, but a configured
credential that is missing, belongs to another tenant or cannot be decrypted
fails the request with 502 and no upstream request. The credential reaches
only the upstream of the registry that references it. The shared advisory
cache used by a mirror of `registry.npmjs.org` fetches anonymously and never
spends a credential. Only ever applies to the mirror: a hosted registry's
packages (`internal/npmpackage`) have no upstream to authenticate against.

## Publish's own scoping

There's no separate "who can publish to this package name" concept
beyond the `npm:publish` and `npm:unpublish` permissions: any token holding
the first can publish, deprecate or retag, and any holding the second can
unpublish, *any* package name in any hosted registry of its tenant. Tenant and registry isolation are real (`internal/npmpackage.Store`
scopes every call by tenant and registry id, and the hosted handlers never
look at another registry's rows), but there's no per-package
ownership/ACL within one registry the way npm's real `access` command
provides for team-scoped packages. See README.md's gaps list.
