# rpm: authentication and authorization

`withRPMAuth` requires HTTP Basic (password = kurra token): the
`baseurl=https://user:pass@host/...` (or `username=`/`password=` in the
`.repo` file) convention a real dnf/yum client sends for a private
repository. **Verified with real dnf5** (`fedora:latest`, 2026-09-29): a
`baseurl=https://x:<token>@host/...` repo is sent as HTTP Basic and works
for both the mirror and a published upstream. yum on non-Fedora
distributions is unverified. See `tests/rpm/README.md`. No RBAC beyond
token validity on the fetch path (mirror and published alike).

## Resolving which upstream a request means

A request's `{upstream_slug}` path segment is resolved against *this
tenant's* own `rpm_upstreams` rows before anything else happens:
`rpmupstream.Store.GetUpstreamBySlug(tenantID, slug)`, scoped by the
authenticated principal's tenant. A slug that doesn't match one of that
tenant's upstreams 404s as "unknown rpm upstream", even if another
tenant uses the same slug: slug uniqueness is per-tenant, so there's no
cross-tenant leak to guard against.

## Outbound credential

A tenant can configure an outbound credential **per rpm upstream**
(`internal/credential`, `ecosystem:"rpm"` + `upstream_id:<rpm_upstreams
row>`): the same shape apt/docker/helm use. A public EPEL/Fedora mirror
needs none; a private vendor repo might need Basic, bearer, or a raw
header, chosen by the tenant via `Scheme`. Attached on the cache-through
path (`repodata/` checksum-named files, packages) and on the live-proxied
`repomd.xml[.asc]` path (`FetchMetadataLive` resolves the same
`(tenantID, "rpm", upstreamID)` credential), so there's no
metadata-vs-content credential gap. TLS client-certificate auth to an
upstream isn't supported. A `published` upstream makes no outbound
requests, so a credential on it is inert.

## Upload authorization (enterprise-only)

The admin upload route needs a Bearer token with `rpm_packages:write`
(granted to the built-in `admin` and `member` roles by migration), a
same-tenant token (`SameAdminTenant`), and an organization license that
includes `FeaturePrivateRegistry` (403 otherwise). Fetching a published
repo uses the same Basic-auth token as a mirror.

## GPG posture

kurra never signs or verifies anything. For a mirror, `repomd.xml.asc` is
passed through as upstream sent it. For a published repo there is no
`repomd.xml.asc` (404): clients must use `repo_gpgcheck=0`. The
per-package signature inside an uploaded `.rpm`'s header is untouched, so
a tenant who signs their own packages can use `gpgcheck=1` with their
public key imported client-side.

## Deleting an upstream also deletes its credential

`DELETE /api/v1/tenants/{tenantID}/rpm-upstreams/{upstreamID}` best-effort
deletes the credential configured for that upstream too
(`deleteOrphanedUpstreamCredential`): `upstream_credentials.upstream_id`
has no DB-level cascade, so this is the application-layer replacement. A
failure is logged, not fatal.
