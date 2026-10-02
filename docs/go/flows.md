# Go modules: API flows

## Mirror

```mermaid
sequenceDiagram
    participant Go as go CLI
    participant CG as kurra
    participant TS as auth.TokenStore
    participant DN as reservations.Denier
    participant GW as cache.Gateway
    participant Up as the registry's upstream

    Go->>CG: GET /go/go-proxy/github.com/pkg/errors/@v/list (Bearer <token>)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
    CG->>CG: resolve slug go-proxy to a mirror registry of the tenant
    CG->>DN: MirrorDenied(tenant, go, github.com/pkg/errors)
    DN-->>CG: not denied (denied is a 403 here, before any cache or upstream access)
    CG->>GW: FetchMetadataLiveStale(artifact scoped to the registry)
    GW->>GW: resolve the registry's upstream credential (none: anonymous; unresolvable: 502)
    GW->>Up: GET /github.com/pkg/errors/@v/list
    Up-->>GW: newline-separated version list (no rewriting needed)
    GW-->>CG: list (the last good copy if the upstream is down)
    CG-->>Go: 200

    Go->>CG: GET /go/go-proxy/github.com/pkg/errors/@v/v0.9.1.zip
    CG->>DN: MirrorDenied(tenant, go, github.com/pkg/errors)
    CG->>GW: FetchWithAdapterAndMode(artifact: registry, name, version=v0.9.1, path="zip")
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>GW: resolve the registry's upstream credential
        GW->>Up: GET /github.com/pkg/errors/@v/v0.9.1.zip
        Up-->>GW: zip bytes (404 or 410 is relayed as is)
        GW->>GW: write to storage under the registry's prefix (.info and .mod the same way)
    end
    CG-->>Go: 200 zip bytes
    CG->>CG: record usage
```

`module` in the route already arrives case-escaped by the `go` tool itself (an
uppercase letter becomes `!`+lowercase). It's passed through verbatim to
upstream and as the cache key, never re-escaped by kurra; the deny list is asked
about the unescaped path.

A checksum database request (`/go/go-proxy/sumdb/sum.golang.org/...`) follows
the same route without the registry's credential and goes to the database's own
host instead of the registry's upstream.

## Hosted: upload

```mermaid
sequenceDiagram
    participant CI as CI / curl
    participant CG as kurra
    participant DB as Postgres
    participant S3 as tenant bucket

    CI->>CG: POST /api/v1/tenants/{t}/registries/{r}/go-modules (multipart)
    CG->>CG: registry is a hosted Go registry of the tenant; license check
    CG->>CG: stream the zip to a temp file while hashing it
    CG->>CG: module.Check, canonical version, zip.CheckZip, go.mod declares the path
    CG->>DB: tx 1: module row, tombstone check, version row as pending (the claim)
    alt version exists, removed, or claimed by another upload
        DB-->>CG: conflict
        CG-->>CI: 409, nothing written
    else claim held
        CG->>S3: PUT <registry-id>/go/blobs/sha256/<digest>
        CG->>DB: tx 2: pending to ready
        CG-->>CI: 201
    end
```

A failed write deletes the claim (and a module row with no other version), so a
retry succeeds; a crash leaves a pending row that readers never see.

## Hosted: read

```mermaid
sequenceDiagram
    participant Go as go CLI
    participant CG as kurra
    participant DB as Postgres
    participant S3 as tenant bucket

    Go->>CG: GET /go/corp/example.com/acme/foo/@v/v1.0.0.zip
    CG->>CG: authenticate, resolve slug corp to a hosted registry of the tenant
    CG->>DB: ready version of the module in this registry
    alt no such module or version
        CG-->>Go: 404 (never a request to an upstream)
    else found
        CG->>S3: GET <registry-id>/go/blobs/sha256/<digest>
        S3-->>CG: zip bytes
        CG-->>Go: 200
    end
```

`@latest`, `@v/list`, `.info` and `.mod` are answered from the database alone.
