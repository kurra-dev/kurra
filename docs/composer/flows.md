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
    CG->>CG: composer.New(UpstreamURL), built per request
    CG->>GW: FetchMetadataLive(artifact{RegistryID, credential id}, adapter)
    GW->>Up: GET /p2/psr/log.json (credentialed if the registry references one)
    Up-->>GW: JSON, dist.url -> https://api.github.com/repos/...
    GW-->>CG: bytes (no cache write)
    CG->>CG: every dist.url -> {base}/composer/packagist/dist/{signed token}
    CG-->>Co: 200 rewritten JSON
```

`packages.json` follows the same shape, but the rewrite sets `metadata-url` to
`{base}/composer/{slug}/p2/%package%.json`, points the advisory `api-url` at the
registry and deletes `providers-url`, `provider-includes` and
`providers-lazy-url`. A body that does not parse as JSON is a 502, never relayed.
`{base}` is `KURRA_BASE_URL`, never the request's `Host`.

## dist/{token} on a mirror: cache-through, possibly a third-party host

```mermaid
sequenceDiagram
    participant Co as composer / curl
    participant CG as kurra
    participant GW as cache.Gateway
    participant Gh as GitHub / GitLab / repo host

    Co->>CG: GET /composer/packagist/dist/{token} (same Basic credentials)
    CG->>CG: authenticate, resolve the registry
    CG->>CG: DecodeOpaqueUpstreamURL("composer-dist", token)
    alt invalid or expired (5 min)
        CG-->>Co: 401
    else token tenant != principal tenant
        CG-->>Co: 403
    else ok
        CG->>GW: FetchWithAdapterAndMode(Artifact{composer, Path: real URL, RegistryID}, adapter)
        alt cache hit
            GW-->>CG: bytes from storage
        else cache miss
            GW->>Gh: GET <real dist URL> (never credentialed)
            Gh-->>GW: archive bytes
            GW->>GW: write to storage
        end
        CG-->>Co: 200 archive
        CG->>CG: record usage (ecosystem "composer")
    end
```

The token already identifies the exact URL. The cache key is the decoded URL
scoped to the registry, so a fresh token for the same archive is still a cache
hit.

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
    CG->>CP: RequireAdminPermission(composer_packages:write)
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
        PS->>PS: tx 2: pending -> ready (a failed write deletes the claim)
        CP-->>Admin: 201 {"ok": true, name, version}
    end

    Co->>CG: GET /composer/{slug}/packages.json
    CG->>CG: resolve registry: kind hosted -> ServePath
    CG-->>Co: {"packages":{}, "metadata-url": "{base}/composer/{slug}/p2/%package%.json"}
    Co->>CG: GET /composer/{slug}/p2/vendor/name.json
    CP->>PS: ListVersions
    CG-->>Co: composer.json + name, version, version_normalized, time, dist{zip, url, shasum}
    Co->>CG: GET /composer/{slug}/files/vendor/name/{version}.zip
    CP->>PS: GetVersion
    CP->>GW: GetDirect
    CG-->>Co: 200 zip
```

The `dist.url` of a hosted package is a plain, unsigned kurra URL under the
registry's prefix (auth is the ordinary Basic check, with tenant-scoped
lookups), unlike a mirror's signed opaque tokens. A miss anywhere in this flow is
a 404 that stops at kurra.
