# NuGet: API flows

## Mirror

```mermaid
sequenceDiagram
    participant Dn as dotnet/nuget CLI
    participant CG as kurra
    participant TS as auth.TokenStore
    participant DN as reservations.Denier
    participant GW as cache.Gateway
    participant Up as the registry's upstream

    Dn->>CG: GET /nuget/nuget-org/v3/index.json (no credentials)
    CG-->>Dn: 401 WWW-Authenticate: Basic
    Dn->>CG: GET /nuget/nuget-org/v3/index.json (Basic, token as password)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
    CG->>CG: resolve slug nuget-org to the tenant's mirror registry
    CG->>GW: FetchMetadataLiveStale(service index of the registry's upstream_url)
    GW->>Up: GET upstream_url (the registry's credential, if it references one)
    Up-->>GW: service index JSON
    CG->>CG: pick the flat container, registration, search resources and remember them
    CG-->>Dn: 200 index of the registry's own URLs (no publish, signature, catalog, vulnerability resources)

    Dn->>CG: GET /nuget/nuget-org/v3-flatcontainer/newtonsoft.json/index.json
    CG->>DN: MirrorDenied(tenant, nuget, id)
    DN-->>CG: not denied (denied: 404, nothing else happens)
    CG->>GW: FetchMetadataLiveStale(version list)
    GW->>Up: GET {PackageBaseAddress}newtonsoft.json/index.json
    Up-->>GW: version list JSON (or the last good copy, flagged stale, when down)
    CG-->>Dn: 200

    Dn->>CG: GET /nuget/nuget-org/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
    CG->>CG: lowercase id and version, bind the file name to them
    CG->>DN: MirrorDenied(tenant, nuget, id)
    CG->>GW: FetchWithAdapterAndMode(artifact under the registry's storage prefix)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>Up: GET {PackageBaseAddress}newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg (credential only if the host is the index's)
        Up-->>GW: package bytes (404 is a 404)
        GW->>GW: write to storage
    end
    CG-->>Dn: 200 package bytes
    CG->>CG: record usage

    Dn->>CG: GET /nuget/nuget-org/v3/registration/newtonsoft.json/index.json
    CG->>GW: FetchMetadataLiveStale(registration document of the upstream's hive)
    CG->>CG: rewrite page, leaf, registration and packageContent URLs to the registry
    CG-->>Dn: 200
```

## Redirect delivery

With delivery mode `redirect`, a `.nupkg` `GET` on a mirror or hosted registry is
answered with a `307` instead of the bytes. `.nuspec` files, the service index,
registration pages and `HEAD` requests never redirect.

```mermaid
sequenceDiagram
    participant Dn as dotnet restore
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Dn->>CG: GET /nuget/team/v3-flatcontainer/acme.core/1.0.0/acme.core.1.0.0.nupkg (Basic)
    CG->>CG: authenticate, refuse a reserved id, cached or pushed, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Dn: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Dn->>S: GET presigned URL (no Authorization)
    S-->>Dn: 200 package bytes
```

## Hosted: push

```mermaid
sequenceDiagram
    participant Dn as dotnet nuget push
    participant CG as kurra
    participant DB as Store (Postgres)
    participant S as storage.Store

    Dn->>CG: GET /nuget/main/v3/index.json (Basic, after a 401 challenge)
    CG-->>Dn: 200 service index (PackagePublish -> /nuget/main/v3/push)
    Dn->>CG: PUT /nuget/main/v3/push/ (X-NuGet-ApiKey, multipart .nupkg)
    CG->>CG: nuget:publish, hosted-registry license
    CG->>CG: stream the part to a temp file (sha256, sha512), bounded
    CG->>CG: read the root .nuspec; check id (ASCII) and version
    CG->>DB: claim: package row, tombstone check, pending version row
    alt version exists or is being pushed or was removed
        DB-->>CG: refused
        CG-->>Dn: 409 / 503 + Retry-After / 403
    else claim held
        CG->>S: put <registry-id>/nuget/blobs/sha256/<sha256> (no transaction open)
        alt write failed
            CG->>DB: delete the claim (and the empty package row)
            CG-->>Dn: 502
        else written
            CG->>DB: pending -> ready
            CG-->>Dn: 201
        end
    end
```

## Hosted: restore

```mermaid
sequenceDiagram
    participant Dn as dotnet restore
    participant CG as kurra
    participant DB as Store
    participant S as storage.Store

    Dn->>CG: GET /nuget/main/v3-flatcontainer/acme.widgets/index.json
    CG->>DB: ready versions (listed or not)
    CG-->>Dn: {"versions": ["1.0.0", ...]} in NuGet order
    Dn->>CG: GET .../acme.widgets/1.0.0/acme.widgets.nuspec
    CG-->>Dn: the pushed nuspec XML (dependencies)
    Dn->>CG: GET .../acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg
    CG->>DB: ready version for the canonical key
    CG->>S: get <registry-id>/nuget/blobs/sha256/<digest>
    CG-->>Dn: 200 package bytes
```

A version that was removed is not a ready row, so the version list omits it and
its files are a 404 that stops at kurra. A package whose versions were all
removed has no ready version, so its version list is a 404 too.

## Hosted: remove, restore and purge

```mermaid
sequenceDiagram
    participant Ad as admin (nuget:delete / registries:admin / registries:hard_delete)
    participant NH as nugethosted
    participant PS as nugetpackage.Store
    participant T as registry_tombstones
    participant S3 as tenant bucket

    Ad->>NH: POST .../nuget-packages/remove {package, version}
    NH->>PS: RemoveVersion (any spelling of the version)
    PS->>PS: tx: lock package, ready row -> removed, revision + 1
    PS->>T: same tx: removed tombstone on the id and canonical version
    NH-->>Ad: 200 (the version is a 404 on every route at once)

    Ad->>NH: POST .../restore {package, version}
    PS->>PS: tx: within retention_days, removed -> ready, clear the removed tombstone
    NH-->>Ad: 200 (409 past retention or when purged)

    Ad->>NH: POST .../purge {package, version}
    PS->>PS: tx: removed -> purged, purged tombstone
    PS->>S3: DELETE <registry-id>/nuget/blobs/sha256/<digest>, under the exclusive registry lock, only if no other row references it
    NH-->>Ad: 200 (repeating it repeats the delete)
```

A push's claim takes the same registry lock shared, so it either commits before a
purge decides what is unreferenced, and its content is kept, or waits and writes
its content after the delete.

## Hosted: pending reaper

```mermaid
sequenceDiagram
    participant R as reaper (River, every KURRA_NUGET_REAPER_INTERVAL)
    participant DB as Postgres
    participant S3 as tenant bucket

    R->>DB: pending rows older than KURRA_NUGET_PENDING_GRACE
    loop each stale claim
        R->>DB: tx: exclusive registry lock, claim still pending and stale, delete it (and an empty package row)
        R->>S3: DELETE the .nupkgs no other row references
        R->>R: audit hosted.pending_reaped
    end
```
