# Maven: authentication and authorization

`withMavenAuth` takes the kurra token from the HTTP Basic password: the
long-established `~/.m2/settings.xml` `<server><username>/<password>`
convention Maven's `wagon-http` transport sends for a private repository, and
the `credentials { username; password }` Gradle sends. It also accepts a
`Bearer` header (Gradle's `HttpHeaderCredentials`, Maven's `<httpHeaders>`) and a
Basic header whose password is empty and whose user name is the token. Maven and
Gradle send credentials only after a challenge, so a 401 carries
`WWW-Authenticate: Basic realm="kurra"`; Maven sends the credentials of a `PUT`
without waiting for one, and a Bearer header is sent from the start. With Basic the
token is the password and the username is ignored.

After authentication every request is resolved to the tenant's registry with the
slug in the path (`api.ResolveRegistry`): a registry of another tenant, an unknown
slug and a removed registry are all a 404 in plain text. A write (`PUT`) needs the
`maven:publish` permission (403 without it, plain text), also on a mirror, where
the answer for a token that has it is 405; a read needs only a valid token. The
write permission is checked in the hosted handler, not by the resolver, so the
refused attempt is audited with the coordinates it named. A
deploy also needs the hosted-registry license (403 with a plain-text body saying
so); reads, the generated metadata and the admin removal, restore and purge do not.

The writer lease of a staged version is held by the token that deployed it (the
session or the user when a request has no token id), so two pipelines that may
deploy one version at the same time must use different tokens. The admin routes
use the admin API's Bearer credential: removing a version needs
`maven:delete`, restoring and promoting one need `registries:admin` and
purging one needs `registries:hard_delete`, on the tenant the token belongs to; each checks the permission after the registry
is found, so a refusal is audited.

## Signing keys

A hosted registry's detached `.asc` signatures are verified against the public
OpenPGP keys registered on it
(`POST /api/v1/tenants/{tenantID}/registries/{registryID}/signing-keys`,
`registries:admin`). kurra holds no private key and never signs. A revoked key
verifies nothing, and a signature made with SHA-1, MD5 or RIPEMD-160, or by a key
that is expired or revoked in its own OpenPGP data, does not verify.

## Outbound credential

A mirror registry references a shared upstream credential
(`upstream_credential_id`, a tenant-scoped object with a scheme, an optional
username and an encrypted secret that many mirrors can use) so kurra's fetch to
its upstream is authenticated: `basic` for a repository that takes HTTP Basic, as
Maven's own inbound convention does, or `bearer`. It is attached to the
cache-through artifact path, to the live-proxied `maven-metadata.xml` request and
to `.meta/` files. A mirror with no reference fetches anonymously and sends no
`Authorization` header at all, not even the client's own token. If a referenced
credential cannot be resolved (it is missing, belongs to another tenant or cannot
be decrypted), the request fails with 502 before any upstream request, rather
than falling back to anonymous. The credential belongs to the upstream's own
origin: a redirect to another origin is followed without it. An upstream 401 or
403 is a 502, so a client does not take it for a bad kurra token. A hosted registry
has no outbound credential: it never reaches an upstream.
