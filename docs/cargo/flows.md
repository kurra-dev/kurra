# Cargo: API flows

## First contact: the `auth-required` bootstrap

`cargo` doesn't know a registry needs a token until it's told, so its
very first request is unauthenticated.

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as kurra
    participant Up as the mirror's upstream index

    Cargo->>CG: GET /cargo/crates-io/config.json (no Authorization)
    CG-->>Cargo: 401 + WWW-Authenticate: Cargo login_url="..." (every kurra route requires a token, unconditionally)
    Note over Cargo: RFC 3139 — retries once, now with Authorization

    Cargo->>CG: GET /cargo/crates-io/config.json (Authorization: <token>)
    CG->>CG: resolve slug "crates-io" to a mirror registry
    CG->>Up: GET /config.json (the registry's credential, if it has one)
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
    participant Idx as upstream index host
    participant Cdn as download host from config.json

    Cargo->>CG: GET /cargo/crates-io/li/bc/libc (Authorization: <token>)
    CG->>CG: reserved-name check (403 before any cache or upstream access)
    CG->>Idx: GET /li/bc/libc (registry credential, if any)
    Idx-->>CG: newline-delimited JSON, one line per version (no URLs to rewrite)
    CG-->>Cargo: 200 (proxied verbatim; the last good copy, marked stale, if the upstream is down)

    Cargo->>CG: GET /cargo/crates-io/api/v1/crates/libc/0.2.169/download
    CG->>CG: reserved-name check
    alt cache hit
        CG->>GW: serve from <registry-id>/... in storage
    else cache miss
        CG->>Idx: index file (for the cksum) and /config.json (for dl)
        CG->>GW: FetchWithAdapterAndMode(artifact)
        GW->>Cdn: GET dl location (credential only if it is the index's origin)
        Cdn-->>GW: .crate bytes
        GW->>GW: verify sha256 = cksum, write to storage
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
        CG->>DB: short tx: version row -> ready (claim reaped: 409)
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

## Redirect delivery

With delivery mode `redirect`, a crate download on a mirror or hosted registry is
answered with a `307` instead of the bytes. The index, `config.json` and `HEAD`
requests never redirect.

```mermaid
sequenceDiagram
    participant Cargo as cargo CLI
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Cargo->>CG: GET /cargo/main/api/v1/crates/left-pad/1.0.0/download (Authorization: <token>)
    CG->>CG: authenticate, refuse a reserved name, cached or published, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Cargo: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Cargo->>S: GET presigned URL (no Authorization)
    S-->>Cargo: 200 .crate bytes
    Cargo->>Cargo: check the index cksum
```
