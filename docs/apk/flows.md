# apk: API flows

## Hosted: upload a package

```mermaid
sequenceDiagram
    participant Tenant as tenant tooling
    participant CG as kurra admin API
    participant ST as apkpackage.Store
    participant S3 as tenant bucket

    Tenant->>CG: POST .../registries/{r}/apk-packages (apk, branch, repositories)
    CG->>CG: license, apk:publish, same tenant, registry is hosted apk
    CG->>CG: stream to a temp file, sha256
    CG->>CG: apkfile.Parse (signature and control segments, .PKGINFO), validate
    CG->>CG: expand noarch into every accepted architecture
    CG->>CG: registered RSA keys: the package signature must verify
    CG->>CG: strict mode: a reservation covers the name
    CG->>CG: public-name check: is the name in a mirror's cached APKINDEX (override or ever-hosted skips it)
    CG->>S3: PutBlob {r}/apk/pool/sha256/{sha256} (no change if already there)
    CG->>ST: PublishPackageChecked(repositories, package, file is stored?)
    Note over ST: one transaction, the registry's content lock shared,<br/>then under the repositories' locks: the file is still stored,<br/>tombstone check, insert or find the package,<br/>refuse same name+version+arch with other content or already listed,<br/>list it, generation + 1
    ST-->>CG: package
    CG->>CG: record the name as ever hosted, audit the publish
    CG->>CG: regenerate each repository
    CG-->>Tenant: 201 {…, repositories: [{snapshot_revision, snapshot_state}]}
```

The file is written before the package is listed, so a listed package always has
its file. A refused upload can leave the file behind, unreferenced, until the
pool reaper deletes it. If the reaper deleted the file between the write and the
listing, the listing reports it missing and the upload writes the file again.

## Hosted: remove, restore, purge

```mermaid
sequenceDiagram
    participant Admin as administrator
    participant CG as kurra admin API
    participant ST as apkpackage.Store
    participant S3 as tenant bucket

    Admin->>CG: POST .../apk-packages/remove (name, version)
    CG->>CG: apk:delete, same tenant, registry is hosted apk
    CG->>ST: RemovePackage
    Note over ST: one transaction: lock the packages (every architecture),<br/>lock the repositories that list them, removed_at,<br/>removed tombstone, generation + 1 on those repositories
    CG->>CG: audit hosted.delete, regenerate each repository
    CG-->>Admin: 200 {packages: [{state: removed}], warnings}
    Admin->>CG: POST .../apk-packages/restore
    CG->>ST: RestorePackage(retention cutoff)
    Note over ST: clear removed_at and the tombstone,<br/>list it again where it was, generation + 1
    Admin->>CG: POST .../apk-packages/purge
    CG->>ST: PurgePackage
    Note over ST: purged_at and a purged tombstone, then with the<br/>content lock exclusive: delete the file unless<br/>another package that is not purged has it
    ST->>S3: Delete {r}/apk/pool/sha256/{sha256}
```

A removed package is neither listed (`ListListed`) nor served (`GetListedPackage`),
so the next snapshot leaves it out and its file is a 404 at once.

## Hosted: the pool reaper

```mermaid
sequenceDiagram
    participant J as reaper job
    participant ST as apkpackage.Store
    participant S3 as tenant bucket

    J->>ST: ListPoolRegistries
    loop each hosted apk registry
        J->>S3: ListPrefix {r}/apk/pool/sha256/
        J->>J: keep the files older than the grace period
        J->>ST: ReapPool(digests)
        Note over ST: content lock exclusive: the digests no package<br/>that is not purged references
        ST->>S3: Delete each unreferenced file
    end
```

## Hosted: regenerate a repository

```mermaid
sequenceDiagram
    participant H as apkhosted
    participant ST as apkpackage.Store
    participant S3 as tenant bucket

    H->>ST: GetRepo, LatestSnapshot
    alt the newest snapshot was built before the repository's latest change
        H->>ST: ListListed(repository)
        H->>H: write the APKINDEX content segment (deterministic)
        H->>S3: write it under index/sha256/{sha256} unless present
        H->>ST: SaveSnapshot(built_generation)
        Note over ST: under the repository's lock: pending (tenant signing)<br/>or active (retires the active one); keeps the newest three
    else up to date
        H-->>H: nothing to do
    end
```

Regeneration runs after an upload, removal or restore, on every read of a
repository's index or packages, when the pending index or the repository list
is fetched, and when a signature arrives. It holds no lock across storage
writes: concurrent callers each build and the store records one snapshot per
change. A repository whose packages were all removed gets a valid index with no
packages.

## Hosted: tenant signing

```mermaid
sequenceDiagram
    participant Tenant as tenant tooling
    participant CG as kurra admin API
    participant ST as apkpackage.Store
    participant S3 as tenant bucket
    participant Apk as apk

    Tenant->>CG: GET .../apk/repositories/v3.20/main/x86_64/pending-index
    CG-->>Tenant: index content segment (X-Kurra-Snapshot-Revision: 3)
    Tenant->>Tenant: openssl dgst -sha256 -sign (kurra never signs)
    Tenant->>CG: PUT .../pending-index/signature?key_name=...&hash=sha256&revision=3
    CG->>CG: license; verify against the registered RSA keys
    CG->>CG: build the signature segment and prepend it to the content segment
    CG->>S3: write the signed APKINDEX.tar.gz
    CG->>ST: ActivatePending(revision 3, signed index)
    ST-->>CG: active snapshot
    CG-->>Tenant: 200 {ok, repository, revision, state: active, signed_by}

    Apk->>CG: GET /apk/corp/v3.20/main/x86_64/APKINDEX.tar.gz
    CG-->>Apk: the signed index
    Apk->>Apk: verify with /etc/apk/keys/{key name}
    Apk->>CG: GET /apk/corp/v3.20/main/x86_64/hello-1.0-r0.apk
    CG-->>Apk: the uploaded .apk
    Apk->>Apk: the control segment hashes to the index's C: checksum
```

A signature for a revision that is no longer pending, or that verifies an older
index, is a 409 `stale_pending`. apk verifies the signature over the gzip bytes of
the content segment, which is why kurra hands out those exact bytes to sign and
puts them behind the signature segment unchanged.

## Mirror: APKINDEX.tar.gz, live-proxied and never cached

```mermaid
sequenceDiagram
    participant Apk as apk / curl
    participant CG as kurra
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as dl-cdn.alpinelinux.org (or any upstream)

    Apk->>CG: GET /apk/alpine/v3.20/main/x86_64/APKINDEX.tar.gz (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>CG: resolve the slug to the tenant's mirror registry
    CG->>CG: branch, repository and architecture inside the mirror's allowlists
    CG->>CG: apk.NewForUpstream(registry's upstream_url), built per request
    CG->>GW: FetchMetadataLiveThrottled(artifact, adapter)
    alt the upstream is backing off (429 / 503 seen)
        GW-->>CG: the last copy, marked stale, or the throttle error
    else
        GW->>Up: GET /v3.20/main/x86_64/APKINDEX.tar.gz (registry's credential)
        alt answers
            Up-->>GW: index bytes (signed by the upstream)
        else fails or throttles
            GW-->>CG: the last copy, marked stale, else 502 / 429 with Retry-After
        end
    end
    GW-->>CG: bytes, relayed verbatim — no cache write
    CG-->>Apk: 200 (ETag of the bytes; HEAD, If-None-Match and Range answered)
```

The gateway's in-memory copy (bounded in bytes) only saves bandwidth to the
upstream and gives the stale copy; it isn't a durable cache the way a package's
is. A credential that is configured but cannot be resolved is a 502 before any
request is made.

## Mirror: package, cache-through after the deny check

```mermaid
sequenceDiagram
    participant Apk as apk / curl
    participant CG as kurra
    participant DN as reservations.Denier
    participant GW as cache.Gateway
    participant Up as dl-cdn.alpinelinux.org

    Apk->>CG: GET /apk/alpine/v3.20/main/x86_64/tzdata-2026b-r0.apk
    CG->>CG: resolve the slug, split the file name -> name "tzdata", version "2026b-r0"
    Note over CG: HEAD is a 405 here: answering it would mean fetching the file
    CG->>DN: is "tzdata" denied for this tenant?
    DN-->>CG: no (denied: 403, nothing fetched, also when cached)
    CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>Up: GET /v3.20/main/x86_64/tzdata-2026b-r0.apk (registry's credential)
        Up-->>GW: bytes
        GW->>GW: write to the registry's prefix
    end
    CG-->>Apk: 200 the whole file (a Range header is ignored)
    CG->>CG: record usage
```

A path that is not one of the shapes above is a 404 without touching the
upstream.

## Delivery mode

apk registries are proxy only: a package `GET` on a mirror or hosted registry is
always streamed through kurra, as in the flows above, and never answered with a
`307` to the tenant's bucket. apk-tools sends its credentials again to a redirect
target, which object storage rejects. Setting the registry's `delivery_mode` to
`redirect` is refused with `422`. See [README.md](README.md#delivery-mode).

## Mirror: eviction

A periodic job (`internal/registries/cacheprune`) lists the catalog rows of
cached apk files under mirror registries that nobody has fetched since the
cutoff (indexes sooner than packages), deletes each stored object, and then
forgets its row. Hosted registries are never listed.
