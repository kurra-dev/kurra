# rpm: API flows

## repomd.xml: live-proxied metadata, never cached

```mermaid
sequenceDiagram
    participant Dnf as dnf / curl
    participant CG as kurra
    participant TS as auth.TokenStore
    participant RS as rpmupstream.Store
    participant GW as cache.Gateway
    participant Up as download.fedoraproject.org (or any configured upstream)

    Dnf->>CG: GET /rpm/epel/repodata/repomd.xml (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>RS: GetUpstreamBySlug(tenantID, "epel")
    RS-->>CG: rpmupstream.Upstream{ID, UpstreamBase, Kind:"mirror"}
    CG->>CG: rpm.New(UpstreamBase) — adapter built per request
    CG->>GW: FetchMetadataLive(artifact, adapter)
    GW->>Up: GET /repodata/repomd.xml
    Up-->>GW: repomd.xml bytes
    GW-->>CG: bytes, relayed verbatim — no cache write
    CG-->>Dnf: 200
```

`repodata/repomd.xml.asc` follows the identical shape. Neither ever
reaches `storage.Store`: `FetchMetadataLive`'s in-memory ETag
revalidation only saves bandwidth to upstream.

## Checksum-named repodata / packages: cache-through, immutable

```mermaid
sequenceDiagram
    participant Dnf as dnf / curl
    participant CG as kurra
    participant RS as rpmupstream.Store
    participant GW as cache.Gateway
    participant Up as upstream mirror

    Dnf->>CG: GET /rpm/epel/Packages/g/gpgverify-1-1.el9.noarch.rpm
    CG->>RS: GetUpstreamBySlug(tenantID, "epel")
    RS-->>CG: rpmupstream.Upstream{ID, UpstreamBase}
    CG->>CG: rpmParsePackageFilename -> name "gpgverify", version "1-1.el9"
    CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for (ecosystem "rpm", this upstream_id)
            GW->>GW: attach credential.Resolved
        end
        GW->>Up: GET /Packages/g/gpgverify-1-1.el9.noarch.rpm
        Up-->>GW: .rpm bytes
        GW->>GW: write to storage
    end
    CG-->>Dnf: 200 .rpm bytes
    CG->>CG: record usage
```

`repodata/{sha256}-primary.xml.xz` etc. follow the same cache-through
shape, with `Name`/`Version` empty.

## Admin: create an upstream, then pull through it immediately

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant RS as rpmupstream.Store
    participant Dnf as dnf / curl

    Admin->>CG: POST /api/v1/tenants/{t}/rpm-upstreams {name, slug, upstream_base, kind?}
    CG->>CG: IsValidRPMUpstreamSlug / IsValidRPMUpstreamBase / kind / RPMUpstreamQuotaOK
    CG->>RS: CreateUpstream(...)
    RS-->>CG: rpmupstream.Upstream{ID, ..., Kind}
    CG-->>Admin: 201

    Note over Dnf,CG: reachable immediately — no separate activation step
    Dnf->>CG: GET /rpm/{slug}/repodata/repomd.xml
    CG-->>Dnf: 200
```

## Publish: upload a package (enterprise-only)

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant RS as rpmupstream.Store
    participant GW as cache.Gateway
    participant PS as rpmpackage.Store

    Admin->>CG: POST .../rpm-upstreams/{id}/packages (multipart rpm=@file.rpm)
    CG->>CG: RequireAdminPermission(rpm_packages:write), SameAdminTenant
    CG->>CG: entitlement HasFeature(private registry)
    CG->>RS: GetUpstream(tenantID, id)
    RS-->>CG: Upstream (must be Kind "published", else 422)
    CG->>CG: rpm.Read(header) -> NEVRA, provides, requires (rpmlib() dropped)
    CG->>CG: sha256 + size of the uploaded bytes
    CG->>GW: PutDirect(rpm-published artifact, bytes)
    CG->>PS: PutPackage(...)
    alt NEVRA already published
        PS-->>CG: ErrPackageExists
        CG->>GW: DeleteDirect (best-effort cleanup)
        CG-->>Admin: 409
    else
        CG-->>Admin: 201 {"ok":true}
    end
```

## Publish: dnf/curl reads a published repo

```mermaid
sequenceDiagram
    participant Dnf as dnf / curl
    participant CG as kurra
    participant PS as rpmpackage.Store
    participant GW as cache.Gateway

    Dnf->>CG: GET /rpm/mine/repodata/repomd.xml
    CG->>CG: upstream Kind == "published" -> RPMPublish.ServePath
    CG->>PS: ListPackages(tenant, upstream)
    CG->>CG: build primary/filelists/other, gzip, checksum
    CG-->>Dnf: 200 repomd.xml (unsigned, revision = now)

    Dnf->>CG: GET /rpm/mine/repodata/primary.xml.gz
    CG->>PS: ListPackages
    CG-->>Dnf: 200 freshly generated, gzipped

    Dnf->>CG: GET /rpm/mine/Packages/kurra-test-1.0.0-1.noarch.rpm
    CG->>PS: GetPackage(name, version, release, arch) (epoch ignored)
    CG->>GW: GetDirect(rpm-published artifact)
    GW-->>CG: stored bytes, unmodified (header signature intact)
    CG-->>Dnf: 200
```

Nothing on this path is cached: the `repodata/` documents are rebuilt
from rows on every read, so a newly uploaded package appears immediately.
`repomd.xml`'s recorded checksums describe the documents as generated for
that request; a client that fetches `primary.xml.gz` after an upload
that landed in between could see a checksum mismatch (unmitigated).
