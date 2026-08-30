# Cargo — API flows

## First contact: the `auth-required` bootstrap

`cargo` doesn't know a registry needs a token until it's told, so its
very first request is unauthenticated.

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as cachegate
    participant Up as index.crates.io

    Cargo->>CG: GET /cargo/config.json (no Authorization)
    CG-->>Cargo: 401 (every cachegate route requires a token, unconditionally)
    Note over Cargo: RFC 3139 — retries once, now with Authorization

    Cargo->>CG: GET /cargo/config.json (Authorization: <token>)
    CG->>Up: GET /config.json (always anonymous)
    Up-->>CG: {"dl": "...", "api": "...", ...}
    CG->>CG: rewrite dl -> cachegate; force auth-required: true
    CG-->>Cargo: 200 rewritten config
    Note over Cargo: caches auth-required — sends the header on every later request, no more retries
```

## Index lookup + download

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as cachegate
    participant GW as cache.Gateway
    participant Idx as index.crates.io
    participant Cdn as static.crates.io

    Cargo->>CG: GET /cargo/li/bc/libc (Authorization: <token>)
    CG->>Idx: GET /li/bc/libc
    Idx-->>CG: newline-delimited JSON, one line per version (no URLs to rewrite)
    CG-->>Cargo: 200 (proxied verbatim)

    Cargo->>CG: GET /cargo/api/v1/crates/libc/0.2.169/download
    CG->>GW: FetchWithMode(artifact)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "cargo"
            GW->>GW: attach credential.Resolved (raw scheme)
        end
        GW->>Cdn: GET /libc/0.2.169/download
        Cdn-->>GW: .crate bytes
        GW->>GW: write to storage
    end
    CG-->>Cargo: 200 .crate bytes
    CG->>CG: record usage
```
