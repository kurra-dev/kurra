# npm: API flows

## Mirror read (the registry's own upstream)

The request path is `/npm/{slug}/...`; the slug is resolved to a registry
first, and the mirror leg below only runs when that registry is a mirror (a
hosted registry answers from its own packages and 404s on a miss). Two
behaviors within the mirror leg, depending on whether the path contains a
`/-/` tarball segment.

```mermaid
sequenceDiagram
    participant Npm as npm CLI
    participant CG as kurra
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as the mirror's upstream

    Npm->>CG: GET /npm/npmjs/left-pad (Bearer <token>)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
    CG->>CG: resolve slug "npmjs" to the tenant's mirror registry
    CG->>CG: refuse (403) a name a hosted registry reserves or the tenant ever hosted
    CG->>GW: FetchMetadataLive(artifact scoped to the registry)
    GW->>GW: coalesce concurrent identical requests (singleflightDoValue)
    GW->>GW: rate-limit wait (shared with the tarball leg's upstream budget)
    opt registry references an upstream credential
        GW->>GW: attach it to the upstream request (502 if it cannot be resolved)
    end
    GW->>GW: look up cached ETag for this tenant+registry+package
    GW->>Up: GET /left-pad (If-None-Match: <cached ETag>, if any)
    alt 304 Not Modified
        Up-->>GW: 304, no body
        GW-->>CG: cached body (from metadataCache)
    else 200
        Up-->>GW: package metadata document + ETag
        GW->>GW: cache the new ETag+body
        GW-->>CG: fresh body
    end
    CG->>CG: rewrite every version's dist.tarball -> <base URL>/npm/npmjs/...
    CG-->>Npm: 200 rewritten metadata

    Npm->>CG: GET /npm/npmjs/left-pad/-/left-pad-1.3.0.tgz (Bearer <token>)
    CG->>CG: refuse (403) a reserved or ever-hosted name, before the cache is read
    CG->>GW: Deliver(artifact stored under the registry's prefix, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt registry references an upstream credential
            GW->>GW: attach it to the upstream request (502 if it cannot be resolved)
        end
        GW->>Up: GET /left-pad/-/left-pad-1.3.0.tgz
        Up-->>GW: tarball bytes
        GW->>GW: write to storage
    end
    CG-->>Npm: 200 tarball bytes
    CG->>CG: record usage (bytes, hit/miss)
```

The metadata leg goes through `cache.Gateway.FetchMetadataLive`, not
`Deliver`. It shares the tarball leg's per-upstream rate
limiter and credential resolution, but deliberately never touches
`storage.Store`: the document is mutable, so it is held in memory only, for
a freshness lifetime of a minute by default, and revalidated with upstream
(via `If-None-Match`) once that has passed, in the background while the
copy is still recent. `Up` here is the upstream of the resolved mirror
registry (`registry.npmjs.org` for the seeded `npmjs` mirror). If the
upstream is unreachable the last packument fetched for that registry is
served. See [README.md](README.md).

## Redirect delivery

With delivery mode `redirect`, a tarball `GET` on a mirror or hosted registry is
answered with a `307` instead of the bytes. Packuments and `HEAD` requests never
redirect. Neither does a tarball requested by Yarn 1 (a `User-Agent` starting
`yarn/1.`): Yarn 1 would send its registry token to the redirect target too, so
kurra streams to it and meters the bytes as served (see
[README.md](README.md#delivery-mode)).

```mermaid
sequenceDiagram
    participant Npm as npm CLI
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Npm->>CG: GET /npm/npmjs/left-pad/-/left-pad-1.3.0.tgz (Bearer <token>)
    CG->>CG: authenticate, refuse a reserved or denied name, cached or published, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Npm: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Npm->>S: GET presigned URL (no Authorization)
    S-->>Npm: 200 tarball bytes
    Npm->>Npm: check dist.integrity from the packument
```

## Publish

```mermaid
sequenceDiagram
    participant Npm as npm CLI
    participant CG as kurra
    participant NP as npmpackage.Store
    participant ST as storage.Store

    Npm->>CG: PUT /npm/team/left-pad (Bearer <token>, npm:publish)
    CG->>CG: resolve slug "team" to a hosted registry (a mirror is refused with 405)
    CG->>CG: payload has _attachments? else: deprecate (see README.md)
    CG->>CG: sha256/sha1/sha512 the tarball bytes — never trust the payload's own dist claims
    CG->>NP: PublishVersion(tenantID, registryID, name, version, store)
    NP->>ST: store: write <registry-id>/npm/left-pad/left-pad-1.0.0.tgz (inside the transaction)
    alt version already published
        NP-->>CG: ErrVersionExists (store never runs)
        CG-->>Npm: 409
    else
        CG->>NP: SetDistTag for each payload dist-tags entry
        CG-->>Npm: 201 {ok, id, rev}
    end

    Npm->>CG: GET /npm/team/left-pad
    CG->>NP: GetPackage, ListVersions (this registry only)
    CG->>CG: build packument — dist always server-derived, never stored client-side
    CG-->>Npm: 200 packument
```

Unpublish is not this simple a round trip. See README.md's "Write
classification" section for the different shapes npm CLI actually sends and
how each is told apart, and how a stale or ambiguous one is refused. An
unpublish is a soft removal (README.md's "Removal, restore and purge"): a
client with a warm npm cache can still install a pinned version from its
cache by the lockfile's integrity, but a clean machine gets a 404.
