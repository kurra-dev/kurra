# apk: authentication and authorization

`withApkAuth` requires HTTP Basic (password = kurra token): the
`https://user:password@host/...` repository URL that apk sends with every
request to a private repository. Every 401 carries
`WWW-Authenticate: Basic realm="kurra"`. Verified against real apk-tools 2.14
and 3.0.8 clients.

## /etc/apk/repositories

```
https://token:kurra_xxxxxxxx@kurra.example.com/apk/corp/v3.20/main
```

- The credentials are part of the URL, which both apk-tools 2 and 3 accept. The
  user name is not checked; the password is the token. apk prints the URL with the password
  masked (`token:*@`).
- The file lists one repository per line; the line ends at the repository
  directory (`v3.20/main`), and apk adds the architecture and the file name.
  A `@tag` before the URL pins packages to it (`apk add name@tag`).
- `/etc/apk/repositories` is readable by everyone in the container; prefer a
  token of a reader for client machines.
- Over plain http the token travels in the clear. Use https wherever you can.

The key that signs the repository goes in `/etc/apk/keys/`, under the key name
the signatures carry. A registry with tenant signing serves the registered
public keys at `/apk/{slug}/keys.pem` and `/apk/{slug}/keys/{key name}`
(authenticated like everything else), for provisioning; apk itself never reads
them. Trust is the client's `/etc/apk/keys`, not these files.

Reading needs `apk:pull`, held by the built-in `admin`, `publisher` and
`reader` roles; `auditor` and `security_manager` cannot pull.

## Resolving which registry a request means

A request's `{slug}` path segment is resolved among the authenticated
principal's tenant's apk registries before anything else happens
(`registries.Resolver.ResolvePath`, scoped by tenant): a slug that is not one
of that tenant's registries is a 404 even if the same slug is another tenant's.
A removed registry is a 404 as well, and its slug is never reused.

## Publishing

Uploads and signature activation are admin API calls and need
`apk:publish` (granted to the `admin` and `publisher` roles) and, for the
organization, a license that includes the hosted-registry feature (a lapsed
license refuses uploads and activations with a 403 but never stops reads).
Listing the repositories and packages and fetching the pending index need
`apk:publish` but no license. Registering signing keys needs
`registries:admin`. Removing a package, or stopping a repository from listing
it (`repositories/remove`), needs `apk:delete`, which `apk:publish` does not
imply. Restoring a package needs `registries:admin` and purging
`registries:hard_delete`; none of these needs a license.
Hosted publishing is admin/API upload only, so `apk:publish` is not one
of the permissions a client protocol checks.

## What a denied package looks like

A mirror refuses a package whose name a hosted registry of the organization
reserves (or the tenant has ever hosted) with a 403, but the mirror's index is
signed by the upstream and cannot be edited, so the package stays listed. apk
asks for it, gets the 403, and fails that download and the transaction that
asked for it. Keep the name out of the mirror's reach: install it from the
hosted repository, tagged (`apk add name@corp`), or do not list the mirror in
the client's repositories. See [README.md](README.md).

## Outbound credential of a mirror

A mirror registry references a shared upstream credential
(`internal/upstreamcred`, `upstream_credential_id` on the registry). A public
Alpine mirror needs none; a private vendor repository might need Basic, bearer,
or a raw header: the tenant picks `Scheme` when configuring the credential, and
`allowed_upstreams` (required) names the URL prefixes it may be sent to; the
mirror's `upstream_url` must lie at or below one. The credential is attached on the cache-through path (packages) and on the
live-proxied `APKINDEX.tar.gz`, so there is no metadata-versus-content
credential gap. A mirror whose credential cannot be resolved makes no request
at all (502), and the credential is not sent when the upstream redirects to
another origin. A mirror with no credential fetches anonymously, and not even
the client's own token is passed on.

## Removing a mirror keeps its credential

A credential is a standalone object that several mirrors may reference, so
removing a mirror registry leaves it in place; delete it with
`DELETE /api/v1/tenants/{tenantID}/upstream-credentials/{id}` once nothing
references it.
