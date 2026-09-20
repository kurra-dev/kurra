# apt — API flows

## InRelease / Packages — live-proxied metadata, never cached

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant TS as auth.TokenStore
    participant AS as aptupstream.Store
    participant GW as cache.Gateway
    participant Up as deb.debian.org (or any configured upstream)

    Apt->>CG: GET /apt/debian/dists/bookworm/InRelease (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>AS: GetUpstreamBySlug(tenantID, "debian")
    AS-->>CG: aptupstream.Upstream{ID, UpstreamBase}
    CG->>CG: apt.New(UpstreamBase) — adapter built fresh, per resolved upstream
    CG->>GW: FetchMetadataLive(artifact, adapter)
    GW->>Up: GET /dists/bookworm/InRelease
    Up-->>GW: InRelease bytes (PGP clearsigned)
    GW-->>CG: bytes, relayed verbatim — no cache write
    CG-->>Apt: 200
```

`dists/{suite}/{component}/binary-{arch}/Packages[.gz|.xz]` follows the
identical shape — same `FetchMetadataLive` call, ETag-conditional
against upstream on a second request. Neither this nor `InRelease`/
`Release`/`Release.gpg` ever reach `storage.Store`: `FetchMetadataLive`'s
own in-memory ETag-revalidation cache only saves bandwidth to upstream,
it isn't a durable cache the way a pool file's is.

## by-hash / pool — cache-through, immutable once published

```mermaid
sequenceDiagram
    participant Apt as apt / curl
    participant CG as kurra
    participant AS as aptupstream.Store
    participant GW as cache.Gateway
    participant Up as deb.debian.org

    Apt->>CG: GET /apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
    CG->>AS: GetUpstreamBySlug(tenantID, "debian")
    AS-->>CG: aptupstream.Upstream{ID, UpstreamBase}
    CG->>CG: aptParsePoolFilename -> name "hello", version "2.10-3"
    CG->>GW: FetchWithAdapterAndMode(artifact, adapter)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for (ecosystem "apt", this upstream_id)
            GW->>GW: attach credential.Resolved
        end
        GW->>Up: GET /pool/main/h/hello/hello_2.10-3_amd64.deb
        Up-->>GW: .deb bytes
        GW->>GW: write to storage
    end
    CG-->>Apt: 200 .deb bytes
    CG->>CG: record usage
```

`dists/.../by-hash/{algo}/{hash}` follows this exact same cache-through
shape — the only difference from a pool file is that `Name`/`Version`
stay empty (an index file has no package name), which is what surfaced
the `CacheKey()` empty-`Name` bug documented in
[data-model.md](data-model.md).

## Admin: create an upstream, then pull through it immediately

```mermaid
sequenceDiagram
    participant Admin as tenant admin
    participant CG as kurra admin API
    participant AS as aptupstream.Store
    participant Apt as apt / curl

    Admin->>CG: POST /api/v1/tenants/{t}/apt-upstreams {name, slug:"debian", upstream_base}
    CG->>CG: IsValidAptUpstreamSlug / IsValidAptUpstreamBase / AptUpstreamQuotaOK
    CG->>AS: CreateUpstream(...)
    AS-->>CG: aptupstream.Upstream{ID, ...}
    CG-->>Admin: 201

    Note over Apt,CG: the new upstream is immediately reachable — no separate activation step
    Apt->>CG: GET /apt/debian/dists/bookworm/InRelease
    CG-->>Apt: 200
```

Verified for real against a live `dev-up` stack (not just this diagram):
an upstream created via the admin API was immediately pullable by slug
in the same session, no propagation delay or cache warm-up needed — see
the apt task list branch 4's verification notes.
