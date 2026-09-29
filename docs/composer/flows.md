# Composer: API flows

## packages.json / p2: live-proxied metadata, dist.url rewritten

```mermaid
sequenceDiagram
    participant Co as composer / curl
    participant CG as kurra
    participant CS as composerupstream.Store
    participant GW as cache.Gateway
    participant Up as repo.packagist.org (or any configured upstream)

    Co->>CG: GET /composer/packagist/p2/psr/log.json (Basic x:<token>)
    CG->>CS: GetUpstreamBySlug(tenantID, "packagist")
    CS-->>CG: Upstream{ID, UpstreamBase, Kind: mirror}
    CG->>CG: composer.New(UpstreamBase) — adapter built per request
    CG->>GW: FetchMetadataLive(artifact, adapter)
    GW->>Up: GET /p2/psr/log.json (credentialed if configured)
    Up-->>GW: JSON, dist.url -> https://api.github.com/repos/...
    GW-->>CG: bytes (no cache write)
    CG->>CG: every dist.url -> {kurra}/composer/packagist/dist/{signed token}
    CG-->>Co: 200 rewritten JSON
```

`packages.json` follows the same shape, but the rewrite sets
`metadata-url` to `{kurra}/composer/{slug}/p2/%package%.json` and deletes
`providers-url`, `provider-includes` and `providers-lazy-url`. If the
body does not parse as JSON, the original bytes are relayed unmodified.

## dist/{token}: cache-through, possibly a third-party host

```mermaid
sequenceDiagram
    participant Co as composer / curl
    participant CG as kurra
    participant GW as cache.Gateway
    participant Gh as GitHub / GitLab / repo host

    Co->>CG: GET /composer/packagist/dist/{token} (same Basic credentials)
    CG->>CG: DecodeOpaqueUpstreamURL("composer-dist", token)
    alt invalid or expired (5 min)
        CG-->>Co: 401
    else token tenant != principal tenant
        CG-->>Co: 403
    else ok
        CG->>GW: FetchWithAdapterAndMode(Artifact{composer, Path: real URL}, adapter)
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

The dist route needs no slug lookup: the token already identifies the
exact URL. The cache key is the decoded URL, so a fresh token for the
same archive is still a cache hit.

## Admin: create an upstream, then pull through it immediately

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant CS as composerupstream.Store
    participant Co as composer / curl

    Admin->>CG: POST /api/v1/tenants/{t}/composer-upstreams {name, slug, upstream_base, kind?}
    CG->>CG: slug / upstream_base / kind validation, quota check
    CG->>CS: CreateUpstream(...)
    CS-->>CG: Upstream{ID, ...}
    CG-->>Admin: 201

    Note over Co,CG: reachable immediately — no separate activation step
    Co->>CG: GET /composer/{slug}/packages.json
    CG-->>Co: 200
```

## Publish (enterprise): upload, then serve from the database

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant CP as composerpublish
    participant GW as cache.Gateway
    participant PS as composerpackage.Store
    participant Co as composer / curl

    Admin->>CG: POST .../composer-upstreams/{id}/packages (multipart version, zip)
    CG->>CP: RequireAdminPermission(composer_packages:write)
    CP->>CP: licensed? upstream exists, kind == published?
    CP->>CP: extract composer.json (root or one dir deep), validate vendor/name
    CP->>GW: PutDirect(composer-published, vendor/name, version, zip)
    CP->>PS: PutVersion(...)
    alt version already exists
        PS-->>CP: ErrVersionExists
        CP->>GW: DeleteDirect (best-effort, no orphaned zip)
        CP-->>Admin: 409
    else ok
        CP-->>Admin: 201 {"ok": true}
    end

    Co->>CG: GET /composer/{slug}/packages.json
    CG->>CG: upstream.Kind == published -> ServePath
    CG-->>Co: {"packages":{}, "metadata-url": ".../p2/%package%.json"}
    Co->>CG: GET /composer/{slug}/p2/vendor/name.json
    CP->>PS: ListVersions
    CG-->>Co: composer.json + version, version_normalized, dist{type:zip, url:.../files/vendor/name/{version}.zip, time}
    Co->>CG: GET /composer/{slug}/files/vendor/name/{version}.zip
    CP->>GW: GetDirect
    CG-->>Co: 200 zip
```

The `dist.url` for published packages is a plain, unsigned kurra URL under
the same slug (auth is the ordinary Basic check, tenant-scoped lookups),
unlike a mirror's signed opaque tokens.
