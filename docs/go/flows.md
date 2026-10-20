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

`module` and the version in the route arrive case-escaped by the `go` tool itself
(an uppercase letter becomes `!`+lowercase). kurra unescapes them once, at the
route: the artifact every control sees (governance, advisories, license,
reputation, minimum age, the deny list, the catalog) carries the module's own
spelling, `github.com/Azure/x` and `v1.0.0-RC1`. Upstream requests and the
object key are written in the escaped spelling, so two modules that differ only
in letter case are two cached objects and an object cached earlier is still
found.

A version query (`@v/master.info`, a commit id, `v1`) is not a release: the
answer moves. Its `.info` is live-proxied like `@latest` (credentialed,
rate-limited, coalesced, served stale when the upstream is down) and never
stored or catalogued. A name-wide block refuses the live documents as well as
the files.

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

## Redirect delivery

With delivery mode `redirect`, a module zip `GET` on a mirror or hosted registry
is answered with a `307` instead of the bytes. `.info`, `.mod`, `list`,
`@latest`, checksum database requests and `HEAD` never redirect. The storage
public endpoint must use https: the `go` command refuses a redirect to http.

```mermaid
sequenceDiagram
    participant Go as go CLI
    participant CG as kurra
    participant S3 as tenant bucket (public endpoint, https)

    Go->>CG: GET /go/corp/example.com/acme/foo/@v/v1.0.0.zip (Basic)
    CG->>CG: authenticate, refuse a reserved path, cached or uploaded, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Go: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Go->>S3: GET presigned URL (no Authorization)
    S3-->>Go: 200 zip bytes
    Go->>Go: check against go.sum or the checksum database
```

## Hosted: removal, restore and purge

```mermaid
sequenceDiagram
    participant Ad as administrator
    participant CG as kurra
    participant DB as Postgres
    participant S3 as tenant bucket
    participant Go as go CLI

    Ad->>CG: POST .../go-modules/remove {module, version}
    CG->>CG: go:delete; hosted Go registry of the tenant (no license check)
    CG->>DB: tx: version row removed, removed tombstone on (module path, canonical version)
    CG-->>Ad: 200, audited
    Go->>CG: GET /go/corp/example.com/acme/foo/@v/v1.0.0.zip
    CG-->>Go: 404 (no mirror is asked)

    Ad->>CG: POST .../go-modules/restore {module, version}
    CG->>DB: tx: within retention_days, row ready, removed tombstone cleared
    CG-->>Ad: 200 (409 after retention or a purge)

    Ad->>CG: POST .../go-modules/purge {module, version}
    CG->>DB: tx: row purged, permanent purged tombstone
    CG->>DB: tx: exclusive registry lock, which zips does no other row reference
    CG->>S3: DELETE <registry-id>/go/blobs/sha256/<digest>
    CG-->>Ad: 200 (repeating it repeats the delete)
```

An upload's claim takes the same registry lock shared, so it either commits
before a purge decides what is unreferenced, and its content is kept, or waits
and writes its content after the delete.

## Hosted: pending reaper

```mermaid
sequenceDiagram
    participant R as reaper (River, every KURRA_GO_REAPER_INTERVAL)
    participant DB as Postgres
    participant S3 as tenant bucket

    R->>DB: pending rows older than KURRA_GO_PENDING_GRACE
    loop each stale claim
        R->>DB: tx: exclusive registry lock, claim still pending and stale, delete it (and an empty module row)
        R->>S3: DELETE the zips no other row references
        R->>R: audit hosted.pending_reaped
    end
```
