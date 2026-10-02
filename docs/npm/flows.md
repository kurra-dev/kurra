# npm: API flows

## Mirror read (registry.npmjs.org, or a tenant's private upstream)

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
    participant Up as registry.npmjs.org

    Npm->>CG: GET /npm/npmjs/left-pad (Bearer <token>)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
    CG->>CG: resolve slug "npmjs" to the tenant's mirror registry
    CG->>GW: FetchMetadataLive(artifact)
    GW->>GW: coalesce concurrent identical requests (singleflightDoValue)
    GW->>GW: rate-limit wait (shared with the tarball leg's upstream budget)
    opt tenant credential configured for ecosystem "npm"
        GW->>GW: attach credential.Resolved to the upstream request
    end
    GW->>GW: look up cached ETag for this tenant+package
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
    CG->>GW: FetchWithMode(artifact)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "npm"
            GW->>GW: attach credential.Resolved to the upstream request
        end
        GW->>Up: GET /left-pad/-/left-pad-1.3.0.tgz
        Up-->>GW: tarball bytes
        GW->>GW: write to storage
    end
    CG-->>Npm: 200 tarball bytes
    CG->>CG: record usage (bytes, hit/miss)
```

The metadata leg goes through `cache.Gateway.FetchMetadataLive`, not
`Fetch`/`FetchWithMode`. It shares the tarball leg's per-upstream rate
limiter and credential resolution, but deliberately never touches
`storage.Store`: the document is mutable, so every request still
revalidates live with upstream (via `If-None-Match`) rather than being
served from a cache hit. `Up` here is whichever adapter
`resolveNpmAdapter` resolves: `registry.npmjs.org` by default, or a
tenant's own configured `npm_upstream_url`. See [README.md](README.md).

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

Unpublish is not this simple a round trip. See README.md's "npm's own
unpublish wire protocol" section for the two different real shapes npm
CLI actually sends, reverse-engineered against a live client
(`npm_publish_livecli_test.go`).
