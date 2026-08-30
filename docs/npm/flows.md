# npm — API flows

## Mirror read (registry.npmjs.org, or a tenant's private upstream)

Every GET first checks whether the tenant has published a package by
this name (`internal/npmpackage`); the mirror leg below only runs on a
miss there. Two behaviors within the mirror leg, depending on whether the
path contains a `/-/` tarball segment.

```mermaid
sequenceDiagram
    participant Npm as npm CLI
    participant CG as cachegate
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as registry.npmjs.org

    Npm->>CG: GET /npm/left-pad (Bearer <token>)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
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
    CG->>CG: rewrite every version's dist.tarball -> cachegate URL
    CG-->>Npm: 200 rewritten metadata

    Npm->>CG: GET /npm/left-pad/-/left-pad-1.3.0.tgz (Bearer <token>)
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
`Fetch`/`FetchWithMode` — it shares the tarball leg's per-upstream rate
limiter and credential resolution, but deliberately never touches
`storage.Store`: the document is mutable, so every request still
revalidates live with upstream (via `If-None-Match`) rather than being
served from a cache hit. `Up` here is whichever adapter
`resolveNpmAdapter` resolves — `registry.npmjs.org` by default, or a
tenant's own configured `npm_upstream_url`. See [README.md](README.md).

## Publish

```mermaid
sequenceDiagram
    participant Npm as npm CLI
    participant CG as cachegate
    participant NP as npmpackage.Store
    participant ST as storage.Store

    Npm->>CG: PUT /npm/left-pad (Bearer <token>, RoleMember+)
    CG->>CG: payload has _attachments? else: deprecate (see README.md)
    CG->>CG: sha256/sha1/sha512 the tarball bytes — never trust the payload's own dist claims
    CG->>ST: PutDirect (Ecosystem "npm-published")
    CG->>NP: PublishVersion(tenantID, name, version)
    alt version already published
        NP-->>CG: ErrVersionExists
        CG->>ST: DeleteDirect (best-effort cleanup)
        CG-->>Npm: 409
    else
        CG->>NP: SetDistTag for each payload dist-tags entry
        CG-->>Npm: 201 {ok, id, rev}
    end

    Npm->>CG: GET /npm/left-pad
    CG->>NP: GetPackage, ListVersions
    CG->>CG: build packument — dist always server-derived, never stored client-side
    CG-->>Npm: 200 packument
```

Unpublish is not this simple a round trip — see README.md's "npm's own
unpublish wire protocol" section for the two different real shapes npm
CLI actually sends, reverse-engineered against a live client
(`npm_publish_livecli_test.go`).
