# rpm: API flows

## Mirror: repomd.xml is live-proxied, never cached

```mermaid
sequenceDiagram
    participant Dnf as dnf / curl
    participant CG as kurra
    participant TS as auth.TokenStore
    participant RR as api.ResolveRegistry
    participant GW as cache.Gateway
    participant Up as the registry's upstream_url

    Dnf->>CG: GET /rpm/epel/repodata/repomd.xml (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>RR: resolve (tenant, "rpm", "epel")
    RR-->>CG: Registry{ID, Kind:"mirror", UpstreamURL, UpstreamCredentialID}
    CG->>CG: rpm.NewForUpstream(UpstreamURL), adapter built per request
    CG->>GW: FetchMetadataLiveThrottled(artifact scoped to the registry, adapter)
    GW->>Up: GET /repodata/repomd.xml (with the registry's credential)
    Up-->>GW: repomd.xml bytes (or an outage: the last good copy, marked stale)
    GW-->>CG: bytes, relayed verbatim, no durable copy
    CG-->>Dnf: 200
```

`repodata/repomd.xml.asc`, `repodata/repomd.xml.key` and any `repodata/` file
without a sha256 in its name follow the identical shape. None of them ever
reaches `storage.Store`.

## Mirror: a package is checked against the deny list, then served from the cache

```mermaid
sequenceDiagram
    participant Dnf as dnf
    participant CG as kurra
    participant DN as reservations.Denier
    participant GW as cache.Gateway
    participant Up as upstream

    Dnf->>CG: GET /rpm/epel/Packages/e/evil-1-1.noarch.rpm
    CG->>DN: MirrorDenied(rpm, name from the file name)
    DN-->>CG: not denied
    CG->>DN: MirrorDenyFilter(rpm): is any name denied?
    opt something is denied (set reused for 30 s)
        CG->>GW: repomd.xml, then the primary file it names
        GW->>Up: (cache-through for a sha256-named primary)
        CG->>CG: stream primary: name, provides, obsoletes of each package
        CG->>CG: locations whose names are denied
    end
    alt this file's location is denied
        CG-->>Dnf: 403 (dnf aborts the transaction)
    else
        CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
        GW-->>CG: bytes (from storage, or fetched and stored)
        CG-->>Dnf: 200 .rpm bytes
    end
```

## Redirect delivery

With delivery mode `redirect`, an `.rpm` or `.drpm` `GET` on a mirror or hosted
registry is answered with a `307` instead of the bytes. `repodata/` and `HEAD`
requests never redirect.

```mermaid
sequenceDiagram
    participant Dnf as dnf
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Dnf->>CG: GET /rpm/epel/Packages/g/gpgverify-1-1.el9.noarch.rpm (Basic)
    CG->>CG: authenticate, deny check, cached or uploaded, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Dnf: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Dnf->>S: GET presigned URL (no Authorization)
    S-->>Dnf: 200 .rpm bytes
    Dnf->>Dnf: check the checksum from the repodata
```

## Mirror: checksum-named repodata and packages are cache-through

```mermaid
sequenceDiagram
    participant Dnf as dnf / curl
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as upstream

    Dnf->>CG: GET /rpm/epel/Packages/g/gpgverify-1-1.el9.noarch.rpm
    CG->>CG: resolve registry; rpmParsePackageFilename -> name "gpgverify", version "1-1.el9"
    CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>GW: resolve the registry's shared credential (fail closed)
        GW->>Up: GET /Packages/g/gpgverify-1-1.el9.noarch.rpm
        Up-->>GW: .rpm bytes
        GW->>GW: for a sha256-named repodata file, the bytes must hash to the name
        GW->>GW: write under the registry's prefix
    end
    CG-->>Dnf: 200 .rpm bytes
    CG->>CG: record usage
```

## Hosted: upload a package

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant KS as signingkeys.Store
    participant PS as rpmpackage.Store
    participant GW as cache.Gateway

    Admin->>CG: POST .../registries/{id}/rpm-packages (multipart rpm=@file.rpm)
    CG->>CG: RequireAdminPermission(rpm:publish), SameAdminTenant
    CG->>CG: registry is hosted RPM of this tenant (404 / 409)
    CG->>CG: entitlement HasFeature(hosted registry)
    CG->>CG: stream to a temp file, sha256, size cap (413)
    CG->>CG: rpmheader.Parse: pre-check, go-rpmutils under recover (422)
    CG->>KS: List(registry)
    CG->>CG: verify every package signature, fail closed (422)
    CG->>PS: PublishPackage: insert pending claim (409 if taken, removed or pending)
    CG->>GW: PutBlob(<registry>/rpm/blobs/sha256/<sha256>), no lock held
    CG->>PS: turn the claim ready, bump the change counter
    CG->>CG: regenerate (below)
    CG-->>Admin: 201 {filename, sha256, snapshot_revision, snapshot_state}
```

## Hosted: regenerate the repodata

```mermaid
sequenceDiagram
    participant CG as kurra
    participant PS as rpmpackage.Store
    participant TS as tenant storage

    CG->>PS: Generation, CoveredGeneration
    alt covered >= generation
        CG-->>CG: nothing to do
    else
        CG->>PS: ListReady (fixed order)
        CG->>CG: primary, filelists, other -> gzip -> <sha256>-<type>.xml.gz
        CG->>TS: put each file under <registry>/rpm/repodata/ unless it exists
        CG->>PS: SaveSnapshot(builtGeneration): under a row lock assign the next revision, render repomd.xml, record active (or pending with tenant signing)
        Note over CG,PS: a builder that finds a snapshot of that counter value or a later one records nothing; the loop starts over while the counter moved
    end
```

## Hosted: dnf reads the repository

```mermaid
sequenceDiagram
    participant Dnf as dnf / curl
    participant CG as kurra
    participant PS as rpmpackage.Store
    participant TS as tenant storage

    Dnf->>CG: GET /rpm/corp/repodata/repomd.xml
    CG->>CG: resolve registry (Kind "hosted") -> RPMHosted.ServePath
    CG->>PS: ActiveSnapshot (a registry without tenant signing regenerates first if behind)
    CG-->>Dnf: 200 repomd.xml + ETag (304 on If-None-Match)

    Dnf->>CG: GET /rpm/corp/repodata/<sha256>-primary.xml.gz
    CG->>TS: get <registry>/rpm/repodata/<sha256>-primary.xml.gz
    CG-->>Dnf: 200, immutable

    Dnf->>CG: GET /rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm
    CG->>PS: GetReady(name, version, release, arch) (epoch ignored)
    CG->>TS: get the content-addressed blob
    CG-->>Dnf: 200, stored bytes unmodified (header signature intact)
```

Nothing on a read generates metadata for a registry that is up to date: the
documents are the stored files the active snapshot names, so a client that
fetches `repomd.xml` and then `primary.xml.gz` across an upload that landed
in between still gets files that match each other.

## Hosted: sign a snapshot (tenant signing)

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant PS as rpmpackage.Store
    participant KS as signingkeys.Store

    Admin->>CG: POST .../rpm-packages
    CG->>PS: SaveSnapshot(pending)
    Note over CG: GET /rpm/corp/repodata/repomd.xml is a 404 until a signature is accepted
    Admin->>CG: GET .../rpm/pending-repomd
    CG-->>Admin: repomd.xml bytes, X-Kurra-Snapshot-Revision
    Admin->>Admin: gpg --detach-sign --armor repomd.xml (outside kurra)
    Admin->>CG: PUT .../rpm/pending-repomd/signature[?revision=N]
    CG->>KS: List(registry)
    CG->>CG: VerifyDetached(keys, pending repomd, signature)
    alt does not verify an older snapshot either
        CG-->>Admin: 422
    else it verifies a replaced snapshot, or revision differs
        CG-->>Admin: 409 stale_pending
    else
        CG->>PS: ActivatePending(revision, signature)
        CG-->>Admin: 200
    end
```

`repodata/repomd.xml.asc` then serves the signature byte for byte next to the
`repomd.xml` it signs.

## Hosted: remove, restore and purge a package

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant PS as rpmpackage.Store
    participant TS as tenant storage

    Admin->>CG: POST .../rpm-packages/remove {name, version, release, arch}
    CG->>PS: RemovePackage: lock row, state removed, removed tombstone, bump counter (one transaction)
    CG->>PS: regenerate (new snapshot without the package; pending with tenant signing)
    CG-->>Admin: 200 (warnings under tenant signing)
    Note over CG: GET .../Packages/<file> is a 404 from here on

    Admin->>CG: POST .../rpm-packages/restore
    CG->>PS: RestorePackage: inside retention, state ready, clear tombstone, bump counter

    Admin->>CG: POST .../rpm-packages/purge
    CG->>PS: PurgePackage: state purged, purged tombstone
    CG->>PS: exclusive registry lock, files no other row references
    PS->>TS: delete the content-addressed blob
    CG-->>Admin: 200
```

A periodic reaper deletes pending rows (and their file) that a crashed upload
left behind once they are older than `KURRA_RPM_PENDING_GRACE`; it takes the
same exclusive lock.
