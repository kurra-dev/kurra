# Go modules — API flows

```mermaid
sequenceDiagram
    participant Go as go CLI
    participant CG as cachegate
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as proxy.golang.org

    Go->>CG: GET /go/github.com/pkg/errors/@v/list (Bearer <token>)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
    CG->>Up: GET /github.com/pkg/errors/@v/list
    Up-->>CG: newline-separated version list (no rewriting needed)
    CG-->>Go: 200

    Go->>CG: GET /go/github.com/pkg/errors/@v/v0.9.1.zip
    CG->>GW: FetchWithMode(artifact: name, version=v0.9.1, path="zip")
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "go"
            GW->>GW: attach credential.Resolved
        end
        GW->>Up: GET /github.com/pkg/errors/@v/v0.9.1.zip
        Up-->>GW: zip bytes
        GW->>GW: write to storage (and independently caches .info/.mod the same way)
    end
    CG-->>Go: 200 zip bytes
    CG->>CG: record usage
```

`module` in the route already arrives case-escaped by the `go` tool
itself (an uppercase letter becomes `!`+lowercase) — passed through
verbatim to upstream and as the cache key, never re-escaped by cachegate.
