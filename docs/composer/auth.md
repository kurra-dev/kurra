# Composer: authentication and authorization

`withComposerAuth` requires a kurra token as the HTTP Basic password (any user
name): Composer's `auth.json` `"http-basic": {host: {username, password}}`
convention
([docs](https://getcomposer.org/doc/articles/http-basic-authentication.md)), or
as a bearer token: its `"bearer": {host: token}` convention
([docs](https://getcomposer.org/doc/articles/authentication-for-private-packages.md#bearer)),
sent as `Authorization: Bearer <token>`. Every 401 carries
`WWW-Authenticate: Basic realm="kurra"` (RFC 9110 section 11.6.1). **Verified
with real Composer 2** (`composer install`, `COMPOSER_AUTH` http-basic and
bearer; a wrong or missing credential is Composer's "required authentication
(HTTP 401)" failure): see `tests/composer/README.md`. There is no RBAC beyond
token validity on the fetch path; the registry a request addresses must belong
to the token's tenant.

The middleware covers every route under `/composer/<slug>/`, dist downloads
included. Unlike `internal/registry/terraform`'s archive route (which
authenticates purely off its own signed token, since a real `terraform` client
never forwards registry credentials to a download URL), Composer's `auth.json`
is matched by *host*, not path. Because `dist.url` points at kurra's own host
(a mirror's is rewritten, a hosted registry's is generated), a real client sends
the same Basic credentials for it automatically (confirmed with Composer 2).

## Resolving which registry a request means

After authentication, `api.ResolveRegistry` maps the `{slug}` path segment to a
Composer registry of the authenticated principal's tenant. Slugs are unique per
tenant and ecosystem, not globally, so a slug that is another tenant's, an
unknown one, and a removed registry are all the same 404 (`registry not found`).
Only then is the request served by the registry's kind. The advisory API's
`POST` is checked as a read.

## The dist token (mirrors)

A dist with a `reference` and an archive type is addressed as
`dists/{vendor}/{package}/{reference}.{type}` and needs no token: the URL holds
no secret, is the same on every request and is what `composer.lock` records. Any
other dist is addressed as `dist/{vendor}/{package}/{token}`, decoded after the
registry is resolved. The token:

- is signed and carries the real (often third-party) dist URL, so a client
  cannot make kurra fetch an arbitrary URL of its choosing;
- is scoped by a purpose string made of `composer-dist`, the registry id and the
  package name, so it opens that registry's download of that package only, and a
  token from another ecosystem's opaque-URL mechanism (Terraform's) does not
  decode here;
- expires after 5 minutes (a client that re-reads `p2` before installing always
  gets a fresh one; a stale token gets 401);
- embeds the issuing tenant id, which must equal the requesting principal's
  tenant (403 otherwise): belt and suspenders against a token copied out of one
  tenant's response and replayed by another.

## Outbound credential (mirrors)

A mirror registry may reference a shared upstream credential
(`upstream_credential_id`, an encrypted tenant-scoped object many mirrors can
use). It is attached to the `packages.json`/`p2` fetch, to an advisory request
made to the registry's own host and to a dist download whose URL is on the
registry's own origin (same scheme and host). A reference that cannot be
resolved (it does not exist, belongs to another tenant, cannot be decrypted, or
the instance has no credential store) fails closed: the request is a `502` and
nothing is sent upstream. A mirror with no reference fetches anonymously, with no
`Authorization` header at all. A public Packagist mirror needs none.

A dist on any other host (GitHub, GitLab, a CDN) is fetched **without** the
credential, and a redirect to another host drops it: attaching the registry's
Packagist or private-repository credential there would hand it to a third party.
A private repository whose dist archives live on a different host behind the
same credential therefore cannot be pulled through yet.

## Upload authorization (hosted registries)

The admin upload requires all of:

- the `composer:publish` RBAC permission (seeded onto the global `admin` and
  `publisher` roles), checked inside the handler so that a refused attempt is
  audited with the registry it named;
- `entitlement.FeatureHostedRegistry` on the tenant's organization (403
  `forbidden` otherwise; checked per upload, never on reads);
- the caller's admin tenant matching `{tenant}` (`SameAdminTenant`), and a
  hosted Composer registry of that tenant in the path.

Setting or clearing the abandoned flag needs only `composer:publish`:
it is not license-gated, so a lapsed organization can still flag a package.
Removing a package version (`composer-packages/remove`) needs `composer:delete`,
which `composer:publish` does not imply; restore stays `registries:admin` and
purge `registries:hard_delete`.
Reads of a hosted registry go through the same Basic or bearer auth as a mirror.
