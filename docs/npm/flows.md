# npm — API flows

One route, two behaviors depending on whether the path contains a
`/-/` tarball segment.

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
    CG->>Up: GET /left-pad (always anonymous)
    Up-->>CG: package metadata document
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

The metadata leg never touches `cache.Gateway` — no coalescing, no
credential, no per-upstream rate limit — see [README.md](README.md)'s
gaps list.
