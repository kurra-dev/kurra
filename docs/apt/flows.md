# apt: API flows

## Hosted: upload a package

```mermaid
sequenceDiagram
    participant Tenant as tenant tooling
    participant CG as kurra admin API
    participant ST as aptpackage.Store
    participant S3 as tenant bucket

    Tenant->>CG: POST .../registries/{r}/apt-packages (deb, suite, component)
    CG->>CG: license, apt:publish, same tenant, registry is hosted apt
    CG->>CG: stream to a temp file, sha256/sha512/md5
    CG->>CG: debfile.Parse (ar, control archive, control file), validate
    CG->>CG: strict mode: a reservation covers the name
    CG->>CG: public-name check: is the name in a mirror's cached Packages indexes (override or ever-hosted skips it)
    CG->>S3: PutBlob {r}/apt/pool/sha256/{sha256} (no change if already there)
    CG->>ST: PublishPackageChecked(suite, component, package, file is stored?)
    Note over ST: one transaction, the registry's content lock shared,<br/>then under the suite's lock: the file is still stored,<br/>tombstone check, insert or find the package,<br/>refuse same name+version with other content,<br/>refuse a version not newer than the suite lists,<br/>list it, supersede older listings, generation + 1
    ST-->>CG: package, superseded versions
    CG->>CG: record the name as ever hosted, audit the publish
    CG->>CG: regenerate the suite
    CG-->>Tenant: 201 {…, superseded, snapshot_revision, snapshot_state}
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
    participant ST as aptpackage.Store
    participant S3 as tenant bucket

    Admin->>CG: POST .../apt-packages/remove (name, version, arch)
    CG->>CG: apt:delete, same tenant, registry is hosted apt
    CG->>ST: RemovePackage
    Note over ST: one transaction: lock the package, lock the suites<br/>that list it, removed_at, removed tombstone,<br/>generation + 1 on those suites
    CG->>CG: audit hosted.delete, regenerate each suite
    CG-->>Admin: 200 {state: removed, warnings}
    Admin->>CG: POST .../apt-packages/restore
    CG->>ST: RestorePackage(retention cutoff)
    Note over ST: clear removed_at and the tombstone, settle the listing<br/>against versions published meanwhile, generation + 1
    Admin->>CG: POST .../apt-packages/purge
    CG->>ST: PurgePackage
    Note over ST: purged_at and a purged tombstone, then with the<br/>content lock exclusive: delete the file unless<br/>another package that is not purged has it
    ST->>S3: Delete {r}/apt/pool/sha256/{sha256}
```

A removed package is neither listed (`ListListed`) nor served (`GetPackage`), so
the next snapshot leaves it out and its file is a 404 at once.

## Hosted: the pool reaper

```mermaid
sequenceDiagram
    participant J as reaper job
    participant ST as aptpackage.Store
    participant S3 as tenant bucket

    J->>ST: ListPoolRegistries
    loop each hosted apt registry
        J->>S3: ListPrefix {r}/apt/pool/sha256/
        J->>J: keep the files older than the grace period
        J->>ST: ReapPool(digests)
        Note over ST: content lock exclusive: the digests no package<br/>that is not purged references
        ST->>S3: Delete each unreferenced file
    end
```

## Hosted: regenerate a suite

```mermaid
sequenceDiagram
    participant H as apthosted
    participant ST as aptpackage.Store
    participant S3 as tenant bucket

    H->>ST: GetSuite, LatestSnapshot
    alt the newest snapshot was built before the suite's latest change
        H->>ST: ListListed(suite)
        H->>H: generate Packages, .gz, .xz per component and architecture
        H->>S3: write each under index/sha256/{sha256} unless present
        H->>ST: SaveSnapshot(built_generation)
        Note over ST: under the suite's lock: later Date than any before,<br/>pending (tenant signing) or active (retires the active one)
    else Valid-Until is set and half the period has passed
        H->>ST: SaveSnapshot(refresh, after revision)
        Note over ST: one renewal however many callers ask
    else up to date
        H-->>H: nothing to do
    end
```

Regeneration runs after an upload, on every read of a suite's `Release`,
signature or index, when the pending `Release` or the suite list is fetched,
and when a signature arrives. It holds no lock across storage writes:
concurrent callers each build and the store records one snapshot per change.

## Hosted: tenant signing

```mermaid
sequenceDiagram
    participant Tenant as tenant tooling
    participant CG as kurra admin API
    participant ST as aptpackage.Store
    participant Apt as apt

    Tenant->>CG: GET .../apt/suites/stable/pending-release
    CG-->>Tenant: Release (X-Kurra-Snapshot-Revision: 3)
    Tenant->>Tenant: gpg --armor --detach-sign, gpg --clearsign (kurra never signs)
    Tenant->>CG: PUT .../pending-release/signature?revision=3 (release_gpg, in_release)
    CG->>CG: license; verify against the registered keys (strict policy)
    CG->>CG: InRelease contains exactly the pending Release
    CG->>ST: ActivatePending(revision 3, signatures)
    ST-->>CG: active snapshot
    CG-->>Tenant: 200 {ok, revision, state: active, signed_by}

    Apt->>CG: GET /apt/corp/dists/stable/InRelease
    CG-->>Apt: the uploaded document, byte for byte
    Apt->>CG: GET .../binary-amd64/by-hash/SHA512/{hash}
    CG-->>Apt: the index file the Release lists
    Apt->>CG: GET /apt/corp/pool/h/hello/hello_1.0-1_amd64.deb
    CG-->>Apt: the uploaded .deb
```

A signature for a revision that is no longer pending, or that verifies an older
`Release`, is a 409 `stale_pending`.

## Mirror: InRelease / Packages, live-proxied and never cached

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as deb.debian.org (or any upstream)

    Apt->>CG: GET /apt/debian/dists/bookworm/InRelease (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>CG: resolve the slug to the tenant's mirror registry
    CG->>CG: apt.NewForUpstream(registry's upstream_url) — adapter built per request
    CG->>GW: FetchMetadataLiveThrottled(artifact, adapter)
    alt the upstream is backing off (429 / 503 seen)
        GW-->>CG: the last copy, marked stale, or the throttle error
    else
        GW->>Up: GET /dists/bookworm/InRelease (registry's credential)
        alt answers
            Up-->>GW: InRelease bytes (PGP clearsigned)
        else fails or throttles
            GW-->>CG: the last copy, marked stale, else 502 / 429 with Retry-After
        end
    end
    GW-->>CG: bytes, relayed verbatim — no cache write
    CG-->>Apt: 200 (ETag of the bytes; HEAD, If-None-Match and Range answered)
```

`dists/{suite}/{component}/binary-{arch}/Packages[.gz|.xz]` and every other
file of `dists/` that is not by-hash follow the identical shape. None of them
reach `storage.Store`: the gateway's in-memory copy (bounded in bytes) only
saves bandwidth to the upstream and gives the stale copy, it isn't a durable
cache the way a pool file's is. A credential that is configured but cannot be
resolved is a 502 before any request is made.

## Mirror: by-hash, cache-through and verified

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as deb.debian.org

    Apt->>CG: GET /apt/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/{hash}
    CG->>CG: resolve the slug; the digest in the path becomes the expected checksum
    CG->>GW: FetchWithAdapterAndMode(artifact with ExpectedSHA256, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>Up: GET /dists/bookworm/main/binary-amd64/by-hash/SHA256/{hash}
        Up-->>GW: bytes
        alt bytes hash to {hash}
            GW->>GW: write to the registry's prefix
        else
            GW->>GW: delete what was written, answer 502
        end
    end
    CG-->>Apt: 200 bytes
```

## Mirror: pool, cache-through after the deny check

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant DN as reservations.Denier
    participant GW as cache.Gateway
    participant Up as deb.debian.org

    Apt->>CG: GET /apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
    CG->>CG: resolve the slug, PackageFilename -> name "hello", version "2.10-3"
    CG->>DN: is "hello" denied for this tenant?
    DN-->>CG: no (denied: 403, nothing fetched)
    CG->>DN: any name denied at all?
    alt nothing is denied
        CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
    else something is denied and the package is cached
        CG->>GW: fetch (a hit); read the control file from the first bytes
        CG->>CG: Package or Provides denied? 403 : serve
    else something is denied and the package is not cached
        CG->>Up: GET the package, read the control file, drop the connection
        CG->>CG: Package or Provides denied? 403, nothing stored : fetch and cache
    end
    GW-->>CG: bytes (from storage, or fetched and written to the registry's prefix)
    CG-->>Apt: 200 .deb bytes
    CG->>CG: record usage
```

A flat repository's `./` is cleaned off the path before any of this, and a
file that is not one of the shapes above is a 404 without touching the
upstream.

## Redirect delivery

With delivery mode `redirect`, a `.deb` `GET` under `pool/` on a mirror or hosted
registry is answered with a `307` instead of the bytes. `dists/`, source files
and `HEAD` requests never redirect, and a mirror with a denied package name
streams its `.deb` files (see the pool flow above). The storage public endpoint
must use https: apt refuses a redirect to http.

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant S as tenant bucket (public endpoint, https)

    Apt->>CG: GET /apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb (Basic)
    CG->>CG: authenticate, deny check (nothing denied), cached or uploaded, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Apt: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Apt->>S: GET presigned URL (no Authorization)
    S-->>Apt: 200 .deb bytes
    Apt->>Apt: check the hash from the signed Packages index
```

## Mirror: eviction

A periodic job (`internal/registries/cacheprune`) lists the catalog rows of
cached apt files under mirror registries that nobody has fetched since the
cutoff (by-hash files sooner than packages), deletes each stored object, and
then forgets its row. Hosted registries are never listed.
