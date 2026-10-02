# Composer: authentication and authorization

`withComposerAuth` requires HTTP Basic (password = kurra token): Composer's
`auth.json` `"http-basic": {host: {username, password}}` convention
([docs](https://getcomposer.org/doc/articles/http-basic-authentication.md)).
Composer has no native bearer convention. **Verified with real Composer 2**
(`composer install`, `COMPOSER_AUTH` http-basic): see
`tests/composer/README.md`. No RBAC beyond token
validity on the fetch path (read-only for mirrors; published-package
reads are scoped to the principal's tenant).

The middleware covers every route under `/composer/`, `dist/{token}`
included. Unlike `internal/registry/terraform`'s archive route (which
authenticates purely off its own signed token, since a real `terraform`
client never forwards registry credentials to a download URL), Composer's
`auth.json` is matched by *host*, not path. Because `dist.url` is
rewritten to kurra's own host, a real client sends the same Basic
credentials for it automatically (confirmed with Composer 2).

## Resolving which upstream a request means

A request's `{upstream_slug}` resolves against *this tenant's* own
`composer_upstreams` rows: `GetUpstreamBySlug(tenantID, slug)`, scoped by
the authenticated principal's tenant. A slug that isn't one of that
tenant's own 404s as "unknown composer upstream", even if another tenant
uses the same slug: slug uniqueness is per-tenant, not global.

## The dist token

`dist/{token}` is decoded before any slug lookup. The token:

- is signed and carries the real (often third-party) dist URL, so a
  client cannot make kurra fetch an arbitrary URL of its choosing;
- is scoped by a fixed purpose string (`composer-dist`), so a token from
  another ecosystem's opaque-URL mechanism (Terraform's) does not decode
  here;
- expires after 5 minutes (a client that re-reads `p2` before installing
  always gets a fresh one; a stale token gets 401);
- embeds the issuing tenant id, which must equal the requesting
  principal's tenant (403 otherwise): belt and suspenders against a
  token copied out of one tenant's response and replayed by another.

## Outbound credential

A tenant can configure an outbound credential **per Composer upstream**
(`internal/credential`, `ecosystem:"composer"` + `upstream_id`), the same
per-row shape docker/helm/apt use (`isMultiUpstreamEcosystem`). The
tenant picks the `scheme` (basic, bearer, raw header). A public Packagist
mirror needs none.

It is attached to the `packages.json`/`p2` fetch only (`FetchMetadata`
takes it directly). The `dist/{token}` fetch is **deliberately
uncredentialed**: `composer.Adapter` does not implement
`registry.CredentialedAdapter`, because the decoded URL can point at an
unrelated host such as GitHub, and attaching the tenant's Packagist/
private-repo credential there would hand it to a third party. A private
repo whose dist archives live behind the same credential therefore cannot
be pulled through today.

## Publish authorization

The admin upload requires all of:

- the `composer_packages:write` RBAC permission (seeded onto the global
  `admin` and `member` roles; no `<eco>:publish` key since there is no
  client write protocol to mimic);
- `entitlement.FeatureHostedRegistry` on the tenant's organization
  (403 `forbidden` otherwise; checked per upload, never on reads);
- the caller's admin tenant matching `{tenant}` (`SameAdminTenant`).

Reads of a published upstream go through the same Basic auth as a mirror.

## Deleting an upstream also deletes its credential

`DELETE .../composer-upstreams/{upstreamID}` best-effort deletes the
credential configured for it (`deleteOrphanedUpstreamCredential`):
`upstream_credentials.upstream_id` has no DB-level cascade (see
[data-model.md](data-model.md)). A failure is logged, not fatal.
