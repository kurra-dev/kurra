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

Hosted Helm registries are served by the same listener and dispatch (their
charts are OCI artifacts in the same engine), with the Helm permissions and
rules described in [docs/helm](../helm/README.md), and so are Helm OCI
mirrors.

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
  pagination, referrers with the `artifactType` filter (1,000 per page, the
  next page linked with `Link` as the spec allows), ranged blob reads and
  the spec's error codes. Bytes live in the tenant's bucket under the
  registry's key prefix; metadata lives in `oci_*` tables.
- **Mirrors**: digest-addressed manifest and blob GETs are cached through
  `cache.Gateway`; tag-addressed manifest GETs, `tags/list` and referrers are
  live-proxied (a tag can move) and kept as a last good copy for serving stale.
  A sha256 digest-addressed fetch is hashed against the requested digest before
  it is stored or served, and a tag-addressed manifest is hashed against the
  `Docker-Content-Digest` the upstream sent: a mismatch is `502`
  `DIGEST_INVALID` and nothing is cached or served. A tag-addressed manifest is
  also judged by the registry signature and build attestation policies, by the
  digest it resolves to, before it is relayed, as a pull of that digest is: a
  client that pulls by tag never asks for the manifest by digest. Two mirrors of
  one upstream never share cache entries. A mirror takes no pushes: every push or delete
  answers `405` `UNSUPPORTED`. The details are under
  [Mirror registries](#mirror-registries).
- **Login per host**: `docker login <registry host>` works, because the
  challenge and the token endpoint are on the registry's own host (see
  [auth.md](auth.md)). docker stores the credential per host and strips any
  path from a login address, which is why a registry needs a host of its own.
- **Permissions**: `oci:pull` for reads of either kind of registry, `oci:publish`
  for pushes and `oci:delete` for deleting content. All are checked per request against the registry the host
  resolved to; a token of another tenant is refused on every route.
- **Deleting content**: `DELETE` of a manifest by digest or tag and of a blob
  follows the Distribution spec (`202`), needs `oci:delete` (which
  `oci:publish` does not imply) and is per repository. A digest removes the manifest (see
  [Removing and collecting hosted content](#removing-and-collecting-hosted-content)),
  a tag only the tag. A blob a manifest of the repository still names cannot
  be deleted (`409` `DENIED`), so an image that can be pulled never loses a
  layer. The protocol has no yank or deprecate: deleting a tag unlists an
  image, which stays pullable by its digest.
- **Limits**: a manifest over 4 MiB and a blob over `KURRA_OCI_MAX_BLOB_BYTES`
  (default 50 GiB) are `413` `SIZE_INVALID`, and nothing of them is kept.
- **Cosign signatures** are stored like any manifest (as a tag or a referrer)
  and are not checked at push. A signature is pushed as a separate manifest
  after the image, so a push cannot judge the image by it, and which identity
  to trust is the consumer's decision: verify with `cosign verify` when pulling.
  Mirrors do check cosign signatures (see Mirror registries).
- **Audit and usage**: a manifest push is audited (`hosted.publish`) with the
  repository and tag or digest, a manifest or blob delete as `hosted.delete`,
  an administrator's restore and purge as `hosted.restore` and `hosted.purge`,
  untagged cleanup as `hosted.cleanup`, a purge after the retention period as
  `hosted.purge` by the garbage collector, a refused write (missing
  permission, missing license, a blob delete the registry refused) as
  `hosted.refused`, and every download from a hosted registry is metered
  through the same governance seam the other ecosystems use.
- **Conformance**: `make test-conformance-oci-hosted` runs the OCI
  Distribution v1.1.0 conformance suite (pull, push, content discovery and
  content management, one category at a time in repositories of their own,
  because a deleted manifest's digest cannot be pushed again) in its container
  against the hosted engine over in-memory stores, and `make test-conformance-oci-hosted-live` against a fresh
  registry in the dev database and bucket: 76 specs pass and none fail; the
  four the suite skips depend on environment it does not set up. Real-client
  behaviour is covered by `make test-clients-run E=oci`, which runs crane, skopeo,
  Docker with the classic image store and with the containerd image store, and
  this conformance suite against a registry on the isolated stack, and, for
  `HEAD` of manifests and blobs, the digest, media type and length headers
  containerd reads without a `GET`.
- **Registry lifecycle**: an admin removal makes the registry a `404` at once;
  a restore brings it back with its content; a purge deletes its objects and
  metadata rows.
- **Docker Hub rate-limit awareness**: `RateLimit-Limit`/`RateLimit-Remaining`/
  `Retry-After` headers on every Docker Hub response are parsed and stored, and
  once a budget is known to be exhausted kurra fails fast before calling the
  upstream again (see [Mirror registries](#mirror-registries) for what a budget
  is).
- **HA-safe rate limiting**: the per-upstream token bucket and the quota store
  can run backed by Valkey so replicas share one view.
- kurra's own outbound fetch for a mirror runs the challenge-response flow
  against the real upstream (`registry/oci.Adapter`): anonymous when the
  mirror references no credential, credentialed against the realm otherwise.
  A credential that is referenced but cannot be resolved refuses the fetch; it
  never falls back to anonymous.

## Removing and collecting hosted content

A removed image is gone at once but can be brought back for a while; what is
no longer needed is deleted from the bucket later, and never while a push
could still use it.

- **Removal is a soft delete.** `DELETE /v2/<repo>/manifests/<digest>` and an
  administrator's `POST .../docker-images/remove` take the manifest, and every
  tag that points at it, out of the repository. A pull by tag or by digest is
  `404` `MANIFEST_UNKNOWN` at once (`GET` and `HEAD`), the tags leave `tags/list`
  and the manifest leaves the referrers of its subject, and a removed subject
  lists no referrers. The layers and the config only that manifest names are
  hidden in the repository: `GET` and `HEAD` of them are `404`, and they cannot
  be mounted into another repository. Layers another live manifest of the
  repository names stay readable. The rows and objects stay until the content is
  purged. A client that already pulled the image keeps its copy: removal is
  server side only. `DELETE` by tag removes only the tag, which a push can
  point at the image again; it writes no tombstone and cannot be restored.
- **Tombstones are on digests, not tags.** A removal writes a digest tombstone
  for the repository and the manifest's digest in the registry's tombstone
  record. Pushing the same manifest to that repository, by tag or by digest, is
  `409` `DENIED` with the digest in `detail`; the tombstone is per repository, so
  the same image can be pushed to another repository, and a tag can be pushed
  to a different image, so `latest` is never burned. A client uploads the layers
  before the manifest, so the refusal comes with the manifest upload.
- **Restore** (`POST .../docker-images/restore`, `registries:admin`) brings a
  removed image back with the tags the removal took and its layers, within the
  registry's `retention_days` (default 30) of the removal, and clears the
  tombstone so the image can be pushed again. After the retention period, after
  a purge, or when a layer or index child was deleted since, it is `409`.
- **Purge** (`POST .../docker-images/purge`, `registries:hard_delete`) deletes a
  removed image's rows for good and its manifest object from the bucket unless
  another repository of the registry holds the same digest. The tombstone
  becomes permanent: the digest can never be pushed to that repository again and
  a purged image cannot be restored. A purge works on a removed registry, and
  repeating it is safe: an object that could not be deleted stays queued and the
  garbage collector retries it.
- **The package browser lists live tags.** Every tag of a hosted repository is
  filed in the catalog as `docker` (hosted) under the repository name, with the
  tag as its version and the SHA-256 of the manifest it points at. A push under a
  tag, a moved tag, a deleted tag, a removal and a restore keep the rows in step;
  an image pushed by digest alone has no tag and no row. Images pushed before
  this was added are listed once their tags are pushed again. The detail's tag
  list, layers and build history are read from the registry itself
  (`/oci-images/*` with the `docker-published` id), so they are always the live
  state. No SBOM is generated for a hosted image.
- **Garbage collection** runs for every active hosted registry every
  `KURRA_OCI_GC_INTERVAL` (default one hour) and needs no license. It
  (1) removes upload sessions idle for 24 hours with their chunks;
  (2) purges images whose retention period has ended, audited as `hosted.purge`
  by `system:oci-gc`; (3) when the registry sets `untagged_retention_days`, removes
  manifests first pushed at least that many days ago that no tag, no live index
  and no live subject keeps, as `hosted.cleanup`, without a tombstone, so the
  same digest can be pushed again, also after its purge; (4) deletes blob links
  no manifest of their repository names and then blobs no repository links,
  once their grace period has passed; and (5) deletes the objects of everything
  deleted. Untagged manifests are kept for ever unless the policy is set,
  because digest-pinned images are legitimate. Signatures and SBOMs that
  point at a live subject are never cleaned up as untagged.
- **The grace period cannot race a push.** A blob is only collected when it
  was last pushed, linked, mounted or read before `gc_grace_hours` (registry
  `settings`, default 24, 1 to 720) ago; a `HEAD` or `GET` that finds a blob
  restarts its grace period once a quarter of it has passed. Before deleting a
  link or blob the collector takes the row lock a manifest push takes, then
  checks again, so a push that is still writing its manifest is waited for
  and its layers are kept. Objects are never reused: every push writes new
  object keys, so deleting the object of a purged image cannot remove the bytes
  of a later push of the same digest.
- **Settings of a hosted registry**: `gc_grace_hours` and
  `untagged_retention_days` (whole numbers; the first 1 to 720, the second 1 to
  3650, unset by default) are accepted on hosted registries only.

## Namespace and trust

Reservations, strict mode and the ever-hosted record are managed through the
shared admin routes (`/registries/{id}/reservations`, `/shadow-overrides`,
`/ever-hosted`); this section says how a push meets them. An image reference
carries the registry's own host, so these rules differ from the path-addressed
ecosystems in one way: `acme.<base>/team/app` on a hosted registry and
`hub.<base>/team/app` on a mirror are different references, and a client never
merges them. Hosting a repository therefore cannot shadow a public one, and kurra
asks no mirror's upstream about it.

**Reservations and strict mode.** A reservation is a repository-name prefix on
path-segment boundaries, compared in lowercase: `team` covers `team`, `team/app`
and `team/deep/er/app`, not `team-two/app` or `teams`. With strict mode on, the
default for a hosted registry, a write to a repository no reservation of the
registry covers is refused with `403` `DENIED` and a message naming the
repository, before anything is stored or any upload session is created. That
covers every write that names the repository: starting an upload (also with
`?digest=` or `?mount=`), a chunk, finishing an upload and a manifest `PUT`, so
the first request of a push already gets the answer. A reservation lifted in the
middle of a push refuses its next request. Reads, `DELETE` and cancelling an
upload are never held to reservations. A name the registry protocol rejects
(`NAME_INVALID`) is answered as that. An administrator either reserves a prefix
on the registry or turns strict mode off. Another registry's reservations admit
nothing here, and no two hosted registries of an organization may reserve
overlapping prefixes (`team` and `team/sub` overlap, `team` and `team-two` do
not). A new hosted registry therefore refuses every push until a prefix is
reserved.

What `docker push` prints (Docker 29, against a registry in strict mode with
nothing reserved; the daemon shows the registry's message after
`error from registry:` and not the code):

```
The push refers to repository [acme.registry.example.com/team/app]
c3b4f53672a2: Waiting
error from registry: no reservation of this registry covers the repository "team/app", and the registry is in strict mode: a user with the registries:admin permission must reserve a prefix of the repository name on the registry, or turn strict mode off. Nothing was pushed.
```

After `team` is reserved the same push prints `Pushed` for each layer and
`v1: digest: sha256:... size: ...`, and `team-two/app` or `other` are refused
again with the same message.

**The ever-hosted record.** Once a manifest `PUT` has been stored, its repository
is added to the tenant's ever-hosted record, which an administrator can list and
release. Blob uploads and refused manifests leave no name behind: the record is
another store, so it is written after the manifest is stored and not inside the
push. Recording is idempotent, retried three times, and repeated by every later
manifest push to the repository, so a record that failed heals with the next
push. If it still fails the push stands and `ever_hosted.record_failed` is
audited. Unlike the path-addressed ecosystems the record does not feed the mirror
deny list: after `team/app` is pushed the tenant's mirrors still serve their own
`team/app`. Only a reservation makes a mirror refuse a repository, for the whole
prefix and for cached copies too (see [Mirror registries](#mirror-registries)). A
release from the record needs every manifest of the repository purged, or an
explicit confirmation (`confirm=true`).

**Reserving a public name.** Reserving a prefix such as `library` is allowed: the
guardrail only warns. The `201` of the reservation carries a `public_prefix`
warning that the tenant's mirrors will refuse everything the prefix covers, and
the warning is audited as `guardrail.public_prefix`. There is no probe: a
reference cannot name a registry's public repository by accident, a client
cannot pass an override on a push, and the distribution spec has no catalog to
ask which repositories a prefix covers. So no push is ever refused for
shadowing a public name, and `shadow_public_override` is refused (`422`) on a
reservation, because it needs one exact name and a prefix is not.

**Cross-registry rule.** A reservation is refused (`409`, naming the repository
and the registry) when it covers a repository that another hosted registry of the
tenant holds a manifest in, live or removed (an organization-wide reservation
also checks the other tenants, and its refusal names neither tenant, registry
nor repository); a repository whose manifests
are all purged no longer holds the name. A registry's own repositories never
block its own reservation.

`internal/ocihosted/docker_client_test.go` runs a real Docker daemon (the
`docker:dind` image, privileged, with the registry host mapped to the test's
listener) against a strict registry and checks the output above, the push that
succeeds once a prefix is reserved, and the refusal of `team-two/app` and
`other`; it skips when that image is not available locally. The store-backed
rules (strict mode, the record and its retries, cross-registry reservations,
release, tenant isolation) are in `namespace_test.go` against
Postgres.

## Mirror registries

A mirror registry is one upstream (`upstream_url`, any registry that speaks the
distribution spec) and an optional shared upstream credential. Everything below
works from the registry row, so two mirrors never share a cache entry, a
credential budget or a setting.

- **Repository names.** On Docker Hub hosts (`registry-1.docker.io`,
  `index.docker.io`, `docker.io`) a one-segment name such as `alpine` is the
  repository `library/alpine`: the upstream URL, the token scope, the cache key
  and the reservation check all use that name, so `alpine` and `library/alpine`
  are one cached repository. Other upstreams keep names as sent.
- **Tags and referrers.** `tags/list` forwards the validated `n` and `last`
  parameters (anything else is dropped), answers `n=0` itself with an empty list
  and no `Link`, and rewrites the upstream's `Link` header to a kurra-relative
  one (path and paging parameters only, never the upstream's host). Referrers
  (`/v2/<repo>/referrers/<digest>`, optional `artifactType`) are proxied; an
  upstream `404` is passed on as it is so the client falls back to the
  referrers tag schema, and kurra never makes up an index.
- **Signatures.** An image has two records, kept with the cached manifest so a
  pull never waits on the upstream to be judged. The cosign records are read
  from its cosign signature: the signature image (the manifest tagged `sha256-<digest>.sig`),
  and failing that a signature in cosign's bundle format, attached to the image
  as an OCI referrer. The bundle is a DSSE envelope of an in-toto statement about
  the image's digest, of the type `https://sigstore.dev/cosign/sign/v1`, found
  through the upstream's referrers API or, where it has none, the index tagged
  `sha256-<digest>` that other clients keep. At most 16 referrers of an image are
  read, each bundle at most 1 MiB, and only the first page of the answer. A
  referrer of another kind (an SBOM, a provenance attestation) is not a
  signature and is ignored. An image that is not signed costs no pull: a `HEAD`
  for its signature image, a request for its referrers and a `HEAD` for the
  fallback tag, read once for both records.
  - **Registry signature**: a signature made with a cosign key pair, checked
    against the public keys registered on the mirror (`POST
/api/v1/tenants/{tenant_id}/registries/{registry_id}/signing-keys` with
    `key_type` `cosign` and the `cosign.pub` as `public_key`: ECDSA P-256 or RSA
    of 2048 bits or more). The signature policy (`signature_policy`) judges it. A
    signature does not name its key, so an image signed by a key the mirror
    does not hold is `unverifiable`, not `invalid`; `invalid` is a payload that
    names another image or does not match its digest. An image with no
    signature is `unsigned`, and a mirror with no cosign key registered records
    every image `unverifiable`, which `require` refuses. A multi-platform image
    is signed at its index, and the manifests the index lists inherit it.
  - **Registry signature, Notation**: a Notation signature attached to the
    image as an OCI referrer (artifact type
    `application/vnd.cncf.notary.signature`, a JWS or COSE envelope), trusted
    when its certificate chain contains a certificate registered on the mirror
    (`key_type` `notation` and one or more PEM certificates as `public_key`:
    a CA, an intermediate or the signing certificate itself, RSA of 2048 bits
    or more or ECDSA P-256, P-384 or P-521, not yet expired). Registered
    certificates apply to every repository of the mirror. The signature is
    held to the image it names, to its own expiry and to the validity of the
    chain's certificates (at the signing time, for the signing authority
    scheme) and is `invalid` if it fails any of them; one by a certificate the
    mirror does not hold is `unverifiable`. An image signed either way is
    `verified`. At most 16 Notation signatures of an image are read, each at
    most 1 MiB.
  - **Build attestation**: a keyless signature (a Sigstore certificate naming
    the builder), judged under the build attestation policy. An image signed
    only with a key has none: it is `unsigned` here.

  Revocation of a Notation signing certificate (CRL or OCSP) and timestamp
  countersignatures are not checked: a verified Notation signature says so in
  its reason. A certificate is only as current as the registered copy, so
  revoke it on the mirror (`POST .../signing-keys/{key_id}/revoke`) to stop
  trusting a compromised one.

- **Last good copy.** A tag-addressed manifest, a tag listing and a referrers
  listing are fetched conditionally and the last good answer is kept in memory.
  When the upstream is down, times out or answers `429`/`5xx`, that copy is
  served with `Warning`, `Age` and `X-Kurra-Stale` headers instead of the
  failure; a `404`, `401` or `403` drops it. It is kept per tenant and per
  registry and is lost on restart.
- **Credentials and budgets.** A mirror with an upstream credential is metered
  under that credential: its own quota record and its own rate-limit bucket. A
  mirror without one is anonymous, and anonymous pulls draw on one budget per
  upstream shared by every anonymous mirror of every tenant, because Docker
  Hub meters them per egress address (100 per 6 hours, one per architecture of
  a multi-arch image). When that budget is spent, every pull route answers
  `429` `TOOMANYREQUESTS` with `Retry-After` and the detail "add a Docker Hub
  credential to this mirror", without calling the upstream. A `429` or `503`
  from the upstream itself opens a backoff window of its `Retry-After`: until
  it ends the upstream is not called, cached content is still served, and
  tags are served from the last good copy.
- **Add a credential state.** The seeded Docker Hub mirror is anonymous and
  keeps working. Its registry resource carries `credential_recommended: true`
  and a warning until an upstream credential is attached, and neither once one
  is.
- **Blob misses.** By default a layer that is not cached is downloaded into
  storage and checked against policy before the first byte is served
  (`blob_fetch_mode: cache_first`). A mirror can opt into
  `blob_fetch_mode: direct` (registry `settings`): the layer is streamed to
  the client while it is stored, and on the first pull of a layer its digest,
  signature and attestation are checked at the end of the stream instead of
  before the first byte; a layer that fails one is not stored. Choosing or changing it is audited
  (`registry.blob_fetch_mode`). A `fetch_mode` the organization sets (or a
  `fetch_mode_overrides` entry for `docker`) applies instead of the mirror's
  own setting. Manifests are always cache-first.
- **Deny list.** A repository that a reservation of the organization covers
  (repository-name prefixes on `/` boundaries) is `403` `DENIED` on every route
  (manifests, blobs, `tags/list`, referrers, `HEAD` included) before the cache
  or the upstream is looked at, so a copy cached earlier is not served either.
  The record of names ever published to a hosted registry does not feed this
  list for Docker: a reference names its registry host, so a hosted `acme/app`
  and the mirror's `acme/app` never merge in a client, and refusing the mirror's
  would only block the public image. A failed lookup is `502`. Clients show
  kurra's detail for the refused reference; whether a containerd `hosts.toml`
  mirror list moves on to the next host after a `403` is not verified.
- **Upstream authentication never reaches clients.** An upstream `401` or `403`
  (a bad or missing upstream credential) is kurra's own `403` `DENIED` naming
  the mirror's credential, with no `WWW-Authenticate` and none of the upstream's
  body: containerd answers a relayed challenge by sending the client's kurra
  credentials to the challenge's realm. kurra's own challenge always names its
  own realm. An upstream `404` is `404` `MANIFEST_UNKNOWN`, `BLOB_UNKNOWN` or
  `NAME_UNKNOWN`; a body or listing past its cap (4 MiB manifests, 1 MiB
  listings) and every other upstream failure is `502` `UNAVAILABLE`.
- **Not gated by the license.** Mirrors, and creating or reading them, never
  need the hosted-registry feature.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how blob
bytes reach clients, for mirrors and hosted registries alike. The default is
`proxy`: kurra streams every blob, with `Range` support. See
[Delivery mode](../delivery-mode.md) for the setting, inheritance from the tenant
and the `delivery` object in registry responses.

With `redirect`:

- **Redirected:** a `GET` of `/v2/{repo}/blobs/{digest}` for a blob of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or published (hosted) is a
  `307` to a short-lived presigned URL on the tenant's bucket.
- **Always streamed through kurra:** manifests and tags, `tags/list`, referrers,
  every `HEAD`, blobs under the minimum size, and every blob when the
  tenant's store cannot presign.
- **Mirror misses:** a blob miss in `cache_first` mode (the default) is stored
  first and then redirected like a hit. In `direct` mode the miss streams to the
  client while it is stored; later pulls redirect.
- Authentication and the mirror's deny list are checked before a URL is minted: an
  unauthenticated request is `401` and a refused repository is `403`, never a
  redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: an OCI client checks each blob against the digest in the manifest it
pulled, so a blob changed in the bucket is refused. Manifests are still served by
kurra. Redirected bytes are metered as `bytes_redirected`, streamed bytes as
`bytes_served`.

## Missing features / known gaps

- Tag protection is not built for Docker yet.
- Reserving a prefix is never checked against a mirror's upstream (see
  [Namespace and trust](#namespace-and-trust)).
- Garbage collection has no dry run: it deletes what it finds on each run.
- The `/v2/_catalog` listing is not served.
- SBOM generation fetches layers of a mirror anonymously: it does not use the
  mirror's upstream credential yet.
- The shared anonymous budget is keyed by upstream host, not by egress address:
  a deployment with several egress addresses shares one record across them.
- A tag `HEAD` on a mirror is a conditional `GET` of the manifest upstream, not
  an upstream `HEAD`, so it can count against Docker Hub's pull limit; kurra
  does not cache the upstream's bearer tokens, so every cache miss and every
  live route exchanges a token first.
- No SLSA/in-toto provenance ingestion on a mirror (it accepts no pushes); a
  hosted registry stores attestations as ordinary manifests and serves them
  through the referrers API.
- No per-repository RBAC: pulls and pushes are gated by the registry-wide
  permissions, not by repository.
- STS `AssumeRole` against a real cross-account AWS setup isn't verified.

## Control coverage

<!-- controlcoverage:begin -->

Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control             | Coverage      | Needs             | Detail                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| ------------------- | ------------- | ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Name reputation     | ● Covered     |                   |                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| Minimum release age | — Not offered |                   | The registry protocol states no push time, and an image's created time is written by whoever built it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Advisory blocking   | ✕ Gap         |                   | Not covered yet: Kurra generates an SBOM of each image but does not match its packages against advisories, so an image is never reported as clean. That match would run in the background, after the image is cached.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| License policy      | — Not offered |                   | An image has no per-artifact license source.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| Registry signature  | ● Covered     | Keys you register | The registry protocol has no registry signature of its own. An image signed with a cosign key is checked against the keys registered on the mirror, whether the signature is a signature image or a bundle attached as an OCI referrer; a signature does not name its key, so an image signed by a key the mirror does not hold is unverifiable. A Notation signature attached as an OCI referrer is trusted when its certificate chain contains a certificate registered on the mirror, and is held to the image, its expiry and the validity of its certificates; revocation of the signing certificate and timestamp countersignatures are not checked. Keyless cosign signatures are judged under the build attestation policy. |
| Build attestation   | ● Covered     |                   | Keyless cosign signature, whether a signature image or a bundle attached as an OCI referrer. BuildKit's in-toto attestations are not checked.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| Digest check        | ○ Partial     |                   | A manifest or blob requested by digest is held to it. A tag names no digest, so what it resolves to is not held.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control            | Coverage | Needs | Detail                                                                                                                                                                                      |
| ------------------ | -------- | ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Registry signature | ✕ Gap    |       | Cosign and Notation signatures are not checked when an image is pushed: a signature is a separate manifest pushed after the image, and which identity to trust is left to whoever pulls it. |
| Build attestation  | ✕ Gap    |       | BuildKit's in-toto attestations and cosign attestations are pushed as manifests with the image and are not judged, for the same reason.                                                     |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.

<!-- controlcoverage:end -->
