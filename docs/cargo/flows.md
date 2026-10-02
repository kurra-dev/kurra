# Cargo: API flows

## First contact: the `auth-required` bootstrap

`cargo` doesn't know a registry needs a token until it's told, so its
very first request is unauthenticated.

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as kurra
    participant Up as index.crates.io

    Cargo->>CG: GET /cargo/crates/config.json (no Authorization)
    CG-->>Cargo: 401 (every kurra route requires a token, unconditionally)
    Note over Cargo: RFC 3139 — retries once, now with Authorization

    Cargo->>CG: GET /cargo/crates/config.json (Authorization: <token>)
    CG->>CG: resolve slug "crates" to a mirror registry
    CG->>Up: GET /config.json (always anonymous)
    Up-->>CG: {"dl": "...", "api": "...", ...}
    CG->>CG: rewrite dl and api -> the registry's URL; force auth-required: true
    CG-->>Cargo: 200 rewritten config
    Note over Cargo: caches auth-required — sends the header on every later request, no more retries
```

A hosted registry answers the same request with a generated config and no
upstream request.

## Mirror: index lookup + download

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as kurra
    participant GW as cache.Gateway
    participant Idx as index.crates.io
    participant Cdn as static.crates.io

    Cargo->>CG: GET /cargo/crates/li/bc/libc (Authorization: <token>)
    CG->>Idx: GET /li/bc/libc
    Idx-->>CG: newline-delimited JSON, one line per version (no URLs to rewrite)
    CG-->>Cargo: 200 (proxied verbatim)

    Cargo->>CG: GET /cargo/crates/api/v1/crates/libc/0.2.169/download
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

## Hosted: publish

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as kurra
    participant DB as Postgres
    participant S as tenant bucket

    Cargo->>CG: PUT /cargo/main/api/v1/crates/new (Authorization: <token>)
    CG->>CG: resolve slug "main" to a hosted registry; cargo:publish; license
    CG->>CG: check both length prefixes; validate name, version, deps
    CG->>CG: spool the crate to a temp file while hashing it
    CG->>DB: short tx: crate row, tombstone check, version row as pending (the claim)
    alt another publish holds the version, or it exists / was removed
        CG-->>Cargo: 409 {"errors":[{"detail":...}]}
    else claimed
        CG->>S: write <registry-id>/cargo/blobs/sha256/<sha256> (no transaction open)
        CG->>DB: short tx: version row -> ready
        CG-->>Cargo: 200 {"warnings":{...}}
    end
```

## Hosted: resolve and download

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as kurra
    participant DB as Postgres
    participant S as tenant bucket

    Cargo->>CG: GET /cargo/main/le/ft/left-pad
    CG->>DB: ready versions of "left-pad" in this registry
    CG-->>Cargo: 200 NDJSON built from the rows (404 if none; never the mirror)

    Cargo->>CG: GET /cargo/main/api/v1/crates/left-pad/1.0.0/download
    CG->>DB: the ready version row
    CG->>S: read <registry-id>/cargo/blobs/sha256/<content_digest>
    CG-->>Cargo: 200 .crate bytes
```
