# apt — authentication and authorization

`withAptAuth` requires HTTP Basic (password = kurra token) — the
`auth.conf(.d)`/embedded `user:pass@host sources.list` convention a real
apt client sends for a private repository (see
[`apt_auth.conf(5)`](https://manpages.debian.org/bookworm/apt/apt_auth.conf.5.en.html)).
Debian's own spec explicitly leaves the wire-level HTTP auth mechanism
undefined; libcurl's actual behavior for embedded credentials is HTTP
Basic — high confidence, not a directly confirmed guarantee, same
unverified-but-well-established posture as Maven's own Basic-auth
choice (see `docs/maven/auth.md`). **Not verified against a real
`apt-get update`** — see `tests/apt/README.md`. No RBAC beyond token
validity — the fetch path is read-only (no self-hosted publish; see
`docs/apt/README.md`).

## Resolving which upstream a request means

Unlike a fixed-upstream ecosystem (Maven, npm, ...), a request's
`{upstream_slug}` path segment has to resolve against *this tenant's*
own configured `apt_upstreams` rows before anything else happens —
`aptupstream.Store.GetUpstreamBySlug(tenantID, slug)`, scoped by the
already-authenticated principal's tenant. A slug that doesn't match one
of that tenant's own upstreams 404s as "unknown apt upstream," even if
the exact same slug is in use by a *different* tenant — slug uniqueness
is per-tenant, not global (unlike OCI's globally-claimed hostname), so
there's no cross-tenant leak here to guard against in the first place.

## Outbound credential

A tenant can configure an outbound credential **per apt upstream**
(`internal/credential`, `ecosystem:"apt"` + `upstream_id:<apt_upstreams
row>`) — the same per-upstream-row shape docker/helm already use,
reused unchanged (`isMultiUpstreamEcosystem` groups all three). A public
Debian/Ubuntu mirror needs none at all; a private vendor repo might need
Basic, bearer, or a raw header — the tenant picks `Scheme` when
configuring the credential, kurra doesn't assume "the" convention for
apt the way it doesn't for any other ecosystem's tenant-configured
upstream. Attached only on the cache-through path (pool files,
by-hash index files); the live-proxied `InRelease`/`Release`/`Packages`
path is credentialed too (`FetchMetadataLive` resolves the same
`(tenantID, "apt", upstreamID)` credential), so — unlike Maven's fixed-
upstream metadata gap noted in `docs/maven/auth.md` — there's no
metadata-vs-content credential gap here.

## Deleting an upstream also deletes its credential

`DELETE /api/v1/tenants/{tenantID}/apt-upstreams/{upstreamID}` best-
effort deletes the credential configured for that upstream too
(`deleteOrphanedUpstreamCredential`) — `upstream_credentials.upstream_id`
has no DB-level cascade (see [data-model.md](data-model.md)), so this is
the application-layer replacement for it. A failure here is logged, not
fatal: the upstream row is already gone by the time this runs, so a
credential-store hiccup degrades to a harmless leftover row rather than
leaving the upstream stuck undeletable over an unrelated failure.
