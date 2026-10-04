# apt: authentication and authorization

`withAptAuth` requires HTTP Basic (password = kurra token): the
`auth.conf(.d)` / embedded `user:pass@host` convention a real apt client sends
for a private repository (see
[`apt_auth.conf(5)`](https://manpages.debian.org/bookworm/apt/apt_auth.conf.5.en.html)).
Every 401 carries `WWW-Authenticate: Basic realm="kurra"`. Verified against real
apt 2.6 and 3.0 clients.

## auth.conf

```
# /etc/apt/auth.conf.d/kurra.conf
machine https://kurra.example.com/apt/corp/ login token password kurra_xxxxxxxx
```

- **End the path with `/`.** apt matches an `auth.conf` entry by path prefix
  (`apt_auth.conf(5)`: `machine example.org/deb/` does not match
  `/debian`). Without the slash, `.../apt/corp` would also match a registry
  named `corp-eu`, and the credentials meant for one registry would be sent to
  the other. kurra does not reject a slug that is a prefix of another slug of
  the tenant, because the trailing `/` is what keeps them apart; write it.
- **Plain http needs `http://`.** For a repository served over plain http, apt
  refuses to send credentials to an entry that does not say so: it warns
  "Credentials ... match, but the protocol is not encrypted. Annotate with
  http:// to use." and sends none, so the repository answers 401. Use
  `machine http://host:port/apt/corp/ ...`. Use https wherever you can.
- The login name is not checked; the password is the token.

The matching `sources.list` entry, with the repository key in `Signed-By`:

```
deb [signed-by=/etc/apt/keyrings/corp.asc] https://kurra.example.com/apt/corp/ stable main
```

A token needs only to be valid to read: the fetch path has no ecosystem
permission, so any token of the tenant reads the tenant's apt registries.
Prefer a token of a read-only member for client machines.

## Resolving which registry a request means

A request's `{slug}` path segment is resolved among the authenticated
principal's tenant's apt registries before anything else happens
(`registries.Resolver.ResolvePath`, scoped by tenant): a slug that is not one
of that tenant's registries is a 404 even if the same slug is another tenant's.
A removed registry is a 404 as well, and its slug is never reused. Only when
the tenant has no registry of that slug is it looked up among the tenant's
configured mirror upstreams (`aptupstream.Store.GetUpstreamBySlug`).

## Publishing

Uploads and signature activation are admin API calls and need
`apt_packages:write` (granted to the `admin` and `member` roles) and, for the
organization, a license that includes the hosted-registry feature (a lapsed
license refuses uploads and activations with a 403 but never stops reads).
Registering signing keys needs `registries:admin`.

## Pinning, and what a denied package looks like

A mirror refuses a package whose name a hosted registry of the organization
reserves (or the tenant has ever hosted) with a 403, but the repository's
`Release` and `Packages` files are signed by the upstream and cannot be edited,
so the package stays listed. apt then prefers it when its version is the
highest, asks for it, gets the 403 and aborts the whole `apt-get install` with
exit status 100. Pin the name to the repository that should supply it, so apt
never asks the mirror:

```
# /etc/apt/preferences.d/corp
Package: acme-agent
Pin: release o=corp
Pin-Priority: 1001
```

`o=` is the `Origin` of the hosted registry's `Release` file, which is its
slug unless the `origin` setting says otherwise. Do not pin by `origin <host>`
(it matches every registry on the kurra host) and do not try to tell two
mirrors of one distribution apart by `Origin` (each carries its upstream's).
`Package: acme-*` covers a reservation with a trailing `*`. See
[README.md](README.md) for the full behaviour.

## Outbound credential of a mirror

A tenant can configure an outbound credential **per apt upstream**
(`internal/credential`, `ecosystem:"apt"` + `upstream_id:<apt_upstreams
row>`), and a mirror registry references a shared upstream credential. A
public Debian/Ubuntu mirror needs none; a private vendor repo might need Basic,
bearer, or a raw header: the tenant picks `Scheme` when configuring the
credential. The credential is attached on the cache-through path (pool files,
by-hash index files) and on the live-proxied `InRelease`/`Release`/`Packages`
path, so there is no metadata-versus-content credential gap. A mirror whose
credential cannot be resolved makes no request at all (502), and the credential
is not sent when the upstream redirects to another origin. A mirror with no
credential fetches anonymously, and not even the client's own token is passed
on.

## Deleting an upstream also deletes its credential

`DELETE /api/v1/tenants/{tenantID}/apt-upstreams/{upstreamID}` best-effort
deletes the credential configured for that upstream too
(`deleteOrphanedUpstreamCredential`): `upstream_credentials.upstream_id` has no
DB-level cascade (see [data-model.md](data-model.md)), so this is the
application-layer replacement for it. A failure here is logged, not fatal: the
upstream row is already gone by the time this runs.
