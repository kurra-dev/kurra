# apt: API flows

## Hosted: upload a package

```mermaid
sequenceDiagram
    participant Tenant as tenant tooling
    participant CG as kurra admin API
    participant ST as aptpackage.Store
    participant S3 as tenant bucket

    Tenant->>CG: POST .../registries/{r}/apt-packages (deb, suite, component)
    CG->>CG: license, apt_packages:write, same tenant, registry is hosted apt
    CG->>CG: stream to a temp file, sha256/sha512/md5
    CG->>CG: debfile.Parse (ar, control archive, control file), validate
    CG->>CG: strict mode: a reservation covers the name
    CG->>S3: PutBlob {r}/apt/pool/sha256/{sha256} (no change if already there)
    CG->>ST: PublishPackage(suite, component, package)
    Note over ST: one transaction under the suite's lock:<br/>tombstone check, insert or find the package,<br/>refuse same name+version with other content,<br/>refuse a version not newer than the suite lists,<br/>list it, supersede older listings, generation + 1
    ST-->>CG: package, superseded versions
    CG->>CG: record the name as ever hosted, audit the publish
    CG->>CG: regenerate the suite
    CG-->>Tenant: 201 {…, superseded, snapshot_revision, snapshot_state}
```

The file is written before the package is listed, so a listed package always has
its file. A refused upload can leave the file behind, unreferenced.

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
    participant Up as deb.debian.org (or any configured upstream)

    Apt->>CG: GET /apt/debian/dists/bookworm/InRelease (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>CG: resolve the slug: a registry of the tenant, else a configured upstream
    CG->>CG: apt.New(upstream base) — adapter built fresh, per request
    CG->>GW: FetchMetadataLive(artifact, adapter)
    GW->>Up: GET /dists/bookworm/InRelease
    Up-->>GW: InRelease bytes (PGP clearsigned)
    GW-->>CG: bytes, relayed verbatim — no cache write
    CG-->>Apt: 200
```

`dists/{suite}/{component}/binary-{arch}/Packages[.gz|.xz]` follows the
identical shape: same `FetchMetadataLive` call, ETag-conditional against
upstream on a second request. Neither this nor `InRelease`/`Release`/
`Release.gpg` ever reach `storage.Store`: `FetchMetadataLive`'s own in-memory
ETag-revalidation cache only saves bandwidth to upstream, it isn't a durable
cache the way a pool file's is.

## Mirror: by-hash / pool, cache-through and immutable once published

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as deb.debian.org

    Apt->>CG: GET /apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
    CG->>CG: resolve the slug, aptParsePoolFilename -> name "hello", version "2.10-3"
    CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt a credential is configured for the upstream or mirror registry
            GW->>GW: attach credential.Resolved
        end
        GW->>Up: GET /pool/main/h/hello/hello_2.10-3_amd64.deb
        Up-->>GW: .deb bytes
        GW->>GW: write to storage
    end
    CG-->>Apt: 200 .deb bytes
    CG->>CG: record usage
```

`dists/.../by-hash/{algo}/{hash}` follows this exact same cache-through shape:
the only difference from a pool file is that `Name`/`Version` stay empty (an
index file has no package name).
