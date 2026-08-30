# Docker / OCI — API flows

The auth handshake (`GET /v2/` → `401` challenge → `GET /v2/token` → real
pull/push) is identical to Helm's mirror path — see
[docs/helm/flows.md](../helm/flows.md#auth-handshake-mirror-and-virtual-registry-both)
rather than repeating it here. The two flows below are Docker-specific:
a pull with the Docker Hub quota short-circuit, and a push.

## Pull, with Docker Hub quota short-circuit

```mermaid
sequenceDiagram
    participant Docker as docker CLI
    participant CG as cachegate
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

## Push (monolithic blob, digest-addressed manifest)

```mermaid
sequenceDiagram
    participant Docker as docker CLI
    participant CG as cachegate
    participant St as storage / tenant bucket

    Docker->>CG: POST /v2/library/alpine/blobs/uploads/
    CG-->>Docker: 202 Location: blobs/uploads/<uuid>

    Docker->>CG: PUT .../uploads/<uuid>?digest=sha256:<layer> (layer bytes)
    alt presigning store configured (tenant bucket / default S3)
        CG-->>Docker: 307 Location: <presigned bucket URL>
        Note over Docker,St: client replays the PUT body against the bucket directly — not yet verified against every real client's HTTP stack
    else
        CG->>St: cachegate reads + verifies the digest itself, then writes
    end
    CG-->>Docker: 201

    Docker->>CG: PUT /v2/library/alpine/manifests/sha256:<digest> (digest-addressed)
    CG->>St: verify every referenced blob digest exists
    CG->>St: write manifest
    CG-->>Docker: 201 Docker-Content-Digest, Location

    Note over Docker,CG: a tag-addressed PUT here (the shape `docker push image:tag`<br/>actually sends after the digest push) gets 400 — out of scope, see README.md
```
