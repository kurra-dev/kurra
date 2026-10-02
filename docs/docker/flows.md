# Docker / OCI: API flows

The auth handshake (`GET /v2/` → `401` challenge → `GET /v2/token` → real
pull) is identical to Helm's mirror path. See
[docs/helm/flows.md](../helm/flows.md#auth-handshake-mirror-and-virtual-registry-both)
rather than repeating it here. The flow below is Docker-specific: a
pull with the Docker Hub quota short-circuit. A mirror accepts no
pushes: every write answers `405` `UNSUPPORTED` and writes nothing.

## Pull, with Docker Hub quota short-circuit

```mermaid
sequenceDiagram
    participant Docker as docker CLI
    participant CG as kurra
    participant GW as cache.Gateway
    participant Q as quota.Store (Valkey or in-memory)
    participant Up as Docker Hub

    Docker->>CG: GET /v2/library/alpine/manifests/sha256:<digest>
    CG->>GW: FetchWithAdapterAndMode(artifact)
    GW->>Q: Get(tenant+upstream quota key)
    alt already known exhausted (Remaining<=0, ResetAt not yet passed)
        Q-->>GW: exhausted
        GW-->>CG: ErrUpstreamQuotaExhausted
        CG-->>Docker: 429/502 (no upstream call made)
    else not exhausted / unknown
        GW->>Up: GET /v2/library/alpine/manifests/sha256:<digest> (anonymous)
        Up-->>GW: response + RateLimit-Limit/RateLimit-Remaining headers
        GW->>Q: Set(parsed quota snapshot)
        GW->>GW: write to storage (cache hit next time)
        GW-->>CG: manifest bytes
        CG-->>Docker: 200 (Content-Type sniffed, Docker-Content-Digest set)
    end
```

Manifest GET is shown; blob GET follows the same shape and additionally
307-redirects to a presigned bucket URL when the resolved store supports
it, same as Helm's mirror blob path.
