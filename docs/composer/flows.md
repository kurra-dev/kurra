# Composer: API flows

## packages.json / p2 on a mirror: live-proxied metadata, dist.url rewritten

```mermaid
sequenceDiagram
    participant Co as composer / curl
    participant CG as kurra
    participant RR as registries.Resolver
    participant GW as cache.Gateway
    participant Up as repo.packagist.org (or the registry's upstream)

    Co->>CG: GET /composer/packagist/p2/psr/log.json (Basic x:<token>)
    CG->>CG: authenticate token
    CG->>RR: ResolvePath(tenant, composer, "packagist")
    RR-->>CG: Registry{ID, Kind: mirror, UpstreamURL, UpstreamCredentialID}
    CG->>CG: reserved name? 403 before anything else
    CG->>CG: composer.NewForUpstream(UpstreamURL), built per request
    CG->>GW: FetchMetadataLiveStale(artifact{RegistryID, credential id}, adapter)
    GW->>Up: GET /p2/psr/log.json (credentialed if the registry references one, bound to this upstream by allowed_upstreams)
    Up-->>GW: JSON, dist.url -> https://api.github.com/repos/...
    GW-->>CG: bytes (last good copy kept, served stale if the upstream fails)
    CG->>CG: every dist.url -> {base}/composer/packagist/dists/psr/log/{reference}.zip
    CG-->>Co: 200 rewritten JSON
```

`packages.json` follows the same shape, but the rewrite sets `metadata-url` to
`{base}/composer/{slug}/p2/%package%.json`, points the advisory `api-url` at the
registry and deletes `providers-url`, `provider-includes`,
`providers-lazy-url`, `mirrors` and `notify-batch`. A body that does not parse as
JSON is a 502, never relayed. `{base}` is `KURRA_BASE_URL`, never the request's
`Host`.

## dists/{vendor}/{package}/{reference}.{type} on a mirror: cache-through, possibly a third-party host

```mermaid
sequenceDiagram
    participant Co as composer / curl
    participant CG as kurra
    participant GW as cache.Gateway
    participant Up as the registry's upstream
    participant Gh as GitHub / GitLab / repo host

    Co->>CG: GET /composer/packagist/dists/psr/log/{reference}.zip (same Basic credentials)
    CG->>CG: authenticate, resolve the registry
    CG->>CG: reserved name? 403
    CG->>GW: FetchWithAdapterAndMode(Artifact{composer, dists/psr/log/{reference}.zip, RegistryID}, adapter)
    alt cache hit
        GW-->>CG: bytes from the registry's prefix in storage
    else cache miss
        GW->>Up: p2/psr/log.json, then p2/psr/log~dev.json (the metadata cache's last good copy, or live)
        Up-->>GW: documents; the dist with this reference and type names the URL
        alt no such reference
            CG-->>Co: 404
        else rate limited
            GW->>Gh: GET <dist URL>
            Gh-->>GW: 403 and X-RateLimit-Remaining: 0
            CG-->>Co: 503 with Retry-After
        else ok
            GW->>Gh: GET <dist URL> (credential only if the URL is on the upstream's own origin)
            Gh-->>GW: archive bytes
            GW->>GW: write to storage
        end
    end
    CG-->>Co: 200 archive
    CG->>CG: record usage (ecosystem "composer")
```

The URL carries only the package, the reference and the type, so it is the same
on every request and in every `composer.lock`. A dist with no usable reference
is served from `dist/{vendor}/{package}/{token}` instead: the signed token
(valid for that registry, package and tenant for 5 minutes) names the URL
directly, and the cache key is that URL scoped to the registry, so a fresh token
for the same archive is still a cache hit.

## Redirect delivery

With delivery mode `redirect`, a dist archive `GET` on a mirror (`dists/` or
`dist/`) or a hosted registry (`files/`) is answered with a `307` instead of the
bytes. `packages.json`, `p2/` metadata and `HEAD` requests never redirect.

```mermaid
sequenceDiagram
    participant Co as composer
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Co->>CG: GET /composer/packagist/dists/psr/log/{reference}.zip (Basic)
    CG->>CG: authenticate, reserved name? 403, cached, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Co: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Co->>S: GET presigned URL (no Authorization)
    S-->>Co: 200 archive bytes
    Co->>Co: check dist.shasum when the metadata has one
```

A miss in `cache_first` mode is fetched and stored first, then redirected.

## Hosted registry: upload, then serve from the database

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant CP as composerhosted
    participant GW as cache.Gateway
    participant PS as composerpackage.Store
    participant Co as composer / curl

    Admin->>CG: POST .../registries/{id}/composer-packages (multipart version, zip)
    CG->>CP: RequireAdminPermission(composer:publish)
    CP->>CP: registry is a hosted Composer registry of the tenant? licensed?
    CP->>CP: stream the zip to a temp file, computing sha256 and sha1
    CP->>CP: parse the version, read composer.json, validate vendor/name
    CP->>PS: PublishVersion(...)
    PS->>PS: tx 1: package row, tombstone check, version row pending (the claim)
    alt version (or a spelling of it) exists, removed, or claimed by another upload
        PS-->>CP: ErrVersionExists / ErrVersionRemoved / ErrVersionPending
        CP-->>Admin: 409
    else claim held
        PS->>GW: PutBlob(<registry>/composer/blobs/sha256/<digest>), no tx open
        PS->>PS: tx 2: pending -> ready, earlier dev upload -> superseded, revision + 1 (a failed write deletes the claim)
        CP-->>Admin: 201 {"ok": true, name, version, reference}
    end

    Co->>CG: GET /composer/{slug}/packages.json
    CG->>CG: resolve registry: kind hosted -> ServePath
    CG-->>Co: metadata-url, available-packages, list (ETag, Last-Modified)
    Co->>CG: GET /composer/{slug}/p2/vendor/name.json (If-Modified-Since)
    CP->>PS: GetPackage (304 if the validators match), then ListVersions
    CG-->>Co: composer.json + name, version, version_normalized, time, dist{zip, url, reference, shasum}
    Co->>CG: GET /composer/{slug}/files/vendor/name/{version}/{reference}.zip
    CP->>PS: GetVersionByReference
    CP->>GW: GetDirect
    CG-->>Co: 200 zip
```

The `dist.url` of a hosted package is a plain, unsigned kurra URL under the
registry's prefix (auth is the ordinary Basic or bearer check, with
tenant-scoped lookups), unlike a mirror's signed opaque tokens. A package or
version the registry never held is a 404 that stops at kurra; a package whose
versions were all removed is an empty list instead, so Composer does not go on
to the next repository.

## Hosted: remove, restore and purge

```mermaid
sequenceDiagram
    participant Ad as admin (composer:delete / registries:admin / registries:hard_delete)
    participant CP as composerhosted
    participant PS as composerpackage.Store
    participant T as registry_tombstones
    participant S3 as tenant bucket

    Ad->>CP: POST .../composer-packages/remove {package, version}
    CP->>PS: RemoveVersion (any spelling of the version)
    PS->>PS: tx: lock package, ready row -> removed, revision + 1
    PS->>T: same tx: removed tombstone on the normalized release (none for a dev version)
    CP-->>Ad: 200 (the version is a 404 on every route at once)

    Ad->>CP: POST .../restore {package, version}
    PS->>PS: tx: within retention_days, removed -> ready, clear the removed tombstone
    CP-->>Ad: 200 (409 past retention or when purged)

    Ad->>CP: POST .../purge {package, version}
    PS->>PS: tx: removed -> purged, purged tombstone
    PS->>S3: DELETE <registry-id>/composer/blobs/sha256/<digest>, under the exclusive registry lock, only if no other row references it
    CP-->>Ad: 200 (repeating it repeats the delete)
```

An upload's claim takes the same registry lock shared, so it either commits
before a purge decides what is unreferenced, and its content is kept, or waits
and writes its content after the delete.

## Hosted: pending reaper

```mermaid
sequenceDiagram
    participant R as reaper (River, every KURRA_COMPOSER_REAPER_INTERVAL)
    participant DB as Postgres
    participant S3 as tenant bucket

    R->>DB: pending rows older than KURRA_COMPOSER_PENDING_GRACE
    loop each stale claim
        R->>DB: tx: exclusive registry lock, claim still pending and stale, delete it (and an empty package row)
        R->>S3: DELETE the zips no other row references
        R->>R: audit hosted.pending_reaped
    end
```
