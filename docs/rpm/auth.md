# rpm: authentication and authorization

`withRPMAuth` requires HTTP Basic (password = kurra token): the
`baseurl=https://user:pass@host/...` (or `username=`/`password=` in the
`.repo` file) convention a real dnf/yum client sends for a private
repository. **Verified with real dnf5** (`fedora:latest`): a
`baseurl=https://x:<token>@host/...` repo is sent as HTTP Basic and works
for both a mirror and a hosted registry, and so does dnf4 and `yum` in
`rockylinux:9`. Every 401 carries `WWW-Authenticate: Basic realm="kurra"`.
Reads need only a valid token; there is no read permission for RPM.

## Resolving which registry a request means

A request's `{slug}` path segment is resolved against *this tenant's* RPM
registries before anything else happens (`api.ResolveRegistry`), scoped by
the authenticated principal's tenant. A slug that does not match one of
that tenant's active RPM registries is a 404 (`registry not found`), the
same for a removed registry, even if another tenant uses the same slug:
slugs are unique per tenant and ecosystem, so there is no cross-tenant
leak to guard against. The resolved registry (kind, upstream, settings) is
what the handler serves; the request never names a kind.

## Outbound credential

A mirror registry may reference a shared upstream credential
(`upstream_credential_id`, `internal/upstreamcred`): Basic, bearer or a raw
header, chosen by the tenant via the scheme. Many mirrors can reference one
credential, and its secret is never returned by the API. It is attached on
the cache-through path (checksum-named `repodata/` files, packages) and on
the live-proxied path (`repomd.xml` and its signature and key, and
`repodata/` files without a checksum), so there is no
metadata-versus-content credential gap. It goes to the upstream's own origin
only: a redirect to another host is followed without it. A credential that is
configured but cannot be resolved is a 502, never an anonymous fetch. An
upstream that answers 401 or 403 is a 502 to the client, not a 401, so a
client does not take it for a bad kurra token. TLS client-certificate
auth to an upstream is not supported. A hosted registry makes no outbound
requests.

## Upload authorization

The admin upload and signing routes need a Bearer token with
`rpm:publish` (granted to the built-in `admin` and `publisher` roles),
a same-tenant token (`SameAdminTenant`; another tenant's registry id is a
404), and, for the upload and for activating a signed snapshot, an
organization license that includes `FeatureHostedRegistry` (403 otherwise).
Fetching the pending `repomd.xml` and every read of a hosted registry need
no license. Registering and revoking the public keys needs
`registries:admin`.

Removing a package needs `rpm:delete`, which `rpm:publish` does not imply;
restoring needs `registries:admin` and purging `registries:hard_delete`.

## GPG posture

kurra never signs anything and holds no private key. For a mirror,
`repomd.xml.asc` is passed through as upstream sent it and kurra does not
verify it. For a hosted registry:

- **Packages** that carry a signature must verify against a public key
  registered on the registry, or the upload is refused (422); an unsigned
  package is accepted. The `.rpm` is stored and served untouched, so
  `gpgcheck=1` works with the tenant's key imported client-side.
- **`repomd.xml`** is signed by the tenant, outside kurra, when the
  registry's `signing` setting is `tenant`: the tenant uploads the detached
  signature of the pending `repomd.xml`, kurra verifies it against the
  registered keys (a revoked key, a key of another registry and a signature
  of another document all fail) and serves the pair verbatim. With `signing:
  none` there is no `repomd.xml.asc` (404) and clients use
  `repo_gpgcheck=0`.
- Registered keys must be OpenPGP public keys: kurra refuses private key
  material, expired or revoked keys, RSA below 2048 bits and
  algorithms other than RSA, ECDSA and EdDSA; signatures made with SHA-1,
  MD5 or RIPEMD-160 do not verify.
