# npm — authentication and authorization

`withNpmAuth` requires `Authorization: Bearer <cachegate-token>` — npm's
own `_authToken` convention (what `.npmrc`'s `//registry/:_authToken=`
sends). Verified live against a real `npm install`. No RBAC beyond token
validity: npm's fetch path is entirely read-only (metadata + tarball),
so there's no push/write action to gate the way OCI's manifest `PUT`
needs `RoleMember`+.

## Outbound credential

A tenant can configure an outbound credential for the `npm` ecosystem
(`internal/credential`, `Scheme:"bearer"` for a paid npm account's own
token) so cachegate's *upstream* fetch to `registry.npmjs.org` is
authenticated instead of anonymous. It's attached only on the cached
tarball path (`cache.Gateway`'s `fetchUpstream`, via
`registry.CredentialedAdapter`) — the live-proxied metadata request
(`proxyNpmMetadata`) never looks up or attaches a credential, so it's
always anonymous regardless of what's configured. See
[README.md](README.md)'s gaps list.
