# Docker / OCI

Docker registries for the [OCI Distribution
Spec](https://github.com/opencontainers/distribution-spec): what
`docker`, `podman`, `containerd`, `crane`, `skopeo` and `oras` speak. A tenant
has any number of Docker registries, each either a **mirror** (a pull-through
cache in front of one upstream registry) or **hosted** (kurra is the origin and
accepts pushes). A registry is never both.

OCI fixes the API at the root of a host (`https://<host>/v2/`), and clients
accept no path prefix before `/v2/`, so every Docker registry is addressed by a
hostname of its own: `<slug>.<registry base domain>`. The registry hostname
listener (`internal/registries/hostlistener`) resolves the request's `Host` to
the registry row and hands the request to `api.NewOCIHostHandler`, which
dispatches by the registry's kind. The main API host serves no `/v2/` and
answers `404` for a registry hostname.

Helm's OCI mirrors and virtual registries still use the older per-upstream
hostname routing (`api.NewHostRouter`); see [docs/helm](../helm/README.md).

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Running the listener

Set `KURRA_REGISTRY_BASE_DOMAIN` (for example `registry.example.com`) and
`KURRA_REGISTRY_LISTEN_ADDR` (for example `:8443`), and point a wildcard DNS
name and certificate (`*.registry.example.com`) at that listener. With
`KURRA_REGISTRY_TLS_CERT_FILE` and `KURRA_REGISTRY_TLS_KEY_FILE` the listener
terminates TLS itself; without them it speaks plain HTTP for an ingress that
does. Without a base domain no hostname-addressed registry exists, Docker
registries included.

Create a registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"docker",
"kind":"hosted","slug":"acme"}`), then log in and push:

```sh
echo "$KURRA_TOKEN" | docker login acme.registry.example.com -u kurra --password-stdin
docker tag app:1 acme.registry.example.com/team/app:1
docker push acme.registry.example.com/team/app:1
```

Every tenant also starts with a mirror of Docker Hub whose slug is
`docker-hub-` plus a random suffix. A tenant can add mirrors of `ghcr.io`,
`quay.io`, a private registry or any other, each with its own upstream URL and
optional shared upstream credential. The slug is the registry's identity and is
never reused: image references in manifests and lock files carry it.

## Current features

- **Hosted registries** (`internal/ocihosted`, engine in `internal/ociregistry`,
  wire handler in `internal/ociwire`): monolithic, chunked and mounted blob
  uploads with sha256 verification and resumable sessions, manifests of image,
  index and artifact types with their referenced blobs checked, tags with
  pagination, referrers with the `artifactType` filter, ranged blob reads and
  the spec's error codes. Bytes live in the tenant's bucket under the
  registry's key prefix; metadata lives in `oci_*` tables.
- **Mirrors**: digest-addressed manifest and blob GETs are cached through
  `cache.Gateway`; tag-addressed manifest GETs and `tags/list` are live-proxied
  (a tag can move). A sha256 digest-addressed fetch is hashed against the
  requested digest before it is stored or served: a mismatch is `502` and
  nothing is cached. Two mirrors of one upstream never share cache entries. A
  mirror takes no pushes: every push or delete answers `405` `UNSUPPORTED`.
- **Login per host**: `docker login <registry host>` works, because the
  challenge and the token endpoint are on the registry's own host (see
  [auth.md](auth.md)). docker stores the credential per host and strips any
  path from a login address, which is why a registry needs a host of its own.
- **Permissions**: `oci:pull` for reads of either kind of registry, `oci:push`
  for pushes. Both are checked per request against the registry the host
  resolved to; a token of another tenant is refused on every route.
- **Hosted-registry license**: publishing to a hosted registry (starting an
  upload, uploading, putting a manifest) needs the hosted-registry feature;
  reads and cancelling an upload session never do, so an organization whose
  license lapses keeps serving what it pushed.
- **Audit and usage**: a manifest push is audited (`hosted.publish`) with the
  repository and tag or digest, a refused write (missing permission, missing
  license) is audited as `hosted.refused`, and every download from a hosted
  registry is metered through the same governance seam the other ecosystems
  use.
- **Registry lifecycle**: an admin removal makes the registry a `404` at once;
  a restore brings it back with its content; a purge deletes its objects and
  metadata rows.
- **Docker Hub rate-limit awareness** *(enterprise)*: `RateLimit-Limit`/
  `RateLimit-Remaining`/`Retry-After` headers on every Docker Hub response are
  parsed and stored per tenant+upstream; once a tenant is known to be exhausted,
  kurra fails fast before calling upstream again.
- **HA-safe rate limiting** *(enterprise)*: the per-upstream token bucket and
  the quota store can run backed by Valkey so replicas share one view.
- kurra's own outbound fetch for a mirror runs the challenge-response flow
  against the real upstream (`registry/oci.Adapter.fetch`): anonymous when the
  mirror references no credential, credentialed against the realm otherwise.
  A credential that is referenced but cannot be resolved refuses the fetch; it
  never falls back to anonymous.

## Missing features / known gaps

- A hosted registry refuses `DELETE` of a manifest or blob (`405`): removal of
  content, tag protection, namespace reservations, the ever-hosted record and
  strict mode are not built for Docker yet.
- Abandoned upload sessions are expired by the engine but nothing schedules the
  reaper yet; their chunk objects stay until the registry is purged.
- Per-upstream IP allowlists and token scopes, and SBOM generation's use of the
  mirror's upstream credential, still key on the older upstream rows: they do
  not apply to Docker mirror registries yet.
- No SLSA/in-toto provenance ingestion on a mirror (it accepts no pushes); a
  hosted registry stores attestations as ordinary manifests and serves them
  through the referrers API.
- No per-repository RBAC: pulls and pushes are gated by the registry-wide
  permissions, not by repository.
- STS `AssumeRole` against a real cross-account AWS setup isn't verified.
