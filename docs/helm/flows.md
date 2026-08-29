# Helm — API flows

Five flows cover everything Helm-specific: the shared auth handshake, a
mirror pull, a virtual-registry OCI push (with its catalog sync), a
virtual-registry classic upload (with its catalog sync, the reverse
direction), and registry deletion. See [auth.md](auth.md) for the prose
version of the handshake and [api.md](api.md) for every route referenced
here.

## Auth handshake (mirror and virtual registry both)

Every `/v2/*` route — mirror or virtual registry — sits behind the same
`withOCIAuth` middleware and the same real distribution-spec challenge, so
`helm`/`docker`/`oras` all authenticate identically regardless of which
kind of registry they're pointed at.

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant CG as cachegate
    participant TS as auth.TokenStore

    Helm->>CG: GET /v2/ (no Authorization)
    CG-->>Helm: 401 WWW-Authenticate: Bearer realm=".../v2/token", service="<host>"

    Helm->>CG: GET /v2/token (Basic user:<cachegate-token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG-->>Helm: 200 {token, access_token, token_type:"bearer", expires_in}

    Note over CG,TS: The returned token is the same plaintext just verified —<br/>not a new persisted auth.Token. See auth.md.

    Helm->>CG: GET /v2/... Authorization: Bearer <token>
    CG->>TS: VerifyToken(token)
    TS-->>CG: Principal
    CG-->>Helm: 200 ...
```

## Mirror: `helm pull oci://mirror-host/repo --version v`

`Host` resolves to an `oci_upstreams` row (`upstreamCache`); everything
below runs through `internal/registry/oci` + `internal/api/oci.go` —
identical to a Docker pull, see `tests/docker/README.md`.

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant CG as cachegate
    participant GW as cache.Gateway
    participant Up as Real upstream registry

    Note over CG: Host header resolves to this tenant's oci_upstreams row

    Helm->>CG: GET /v2/repo/manifests/v (tag — mutable, never cached)
    CG->>Up: GET /v2/repo/manifests/v
    Up-->>CG: manifest body (contains digest)
    CG-->>Helm: 200 manifest

    Helm->>CG: GET /v2/repo/manifests/sha256:<digest> (immutable)
    CG->>GW: FetchWithAdapterAndMode(digest-addressed artifact)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>Up: fetch manifest
        Up-->>GW: manifest body
        GW->>GW: write to storage
    end
    CG-->>Helm: 200 manifest (Content-Type sniffed, Docker-Content-Digest set)

    Helm->>CG: GET /v2/repo/blobs/sha256:<layer-digest>
    alt tenant bucket configured (presigning store)
        CG-->>Helm: 307 Location: <presigned bucket URL>
        Helm->>Up: (not fetched from upstream again — served from cachegate's storage/bucket)
    else no presigning store
        CG->>GW: fetch/serve digest-addressed blob (cache-first)
        GW-->>CG: bytes
        CG-->>Helm: 200 (streamed)
    end
```

## Virtual registry: `helm push oci://vhost/charts` (OCI, with classic sync)

No upstream involved anywhere — every write lands directly in cachegate's
own storage and catalogs.

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant CG as cachegate
    participant MT as manifesttag.Store
    participant HC as helmchart.Store
    participant St as storage / tenant bucket

    Helm->>CG: POST /v2/charts/blobs/uploads/
    CG-->>Helm: 202 Location: /v2/charts/blobs/uploads/<id>

    Helm->>CG: PUT .../uploads/<id>?digest=sha256:<chart-layer> (chart .tgz bytes)
    CG->>St: presigned PUT (307) or direct write
    CG-->>Helm: 201

    Helm->>CG: PUT .../uploads/<id>?digest=sha256:<config> (chart config JSON)
    CG->>St: presigned PUT (307) or direct write
    CG-->>Helm: 201

    Helm->>CG: PUT /v2/charts/manifests/0.1.0 (tag-addressed)
    CG->>St: verify every referenced blob digest exists
    CG->>St: write manifest at its own sha256 digest
    CG->>MT: UpsertTag(registry, "charts", "0.1.0", digest)
    CG-->>Helm: 201 Docker-Content-Digest, Location: manifests/<digest>

    par best-effort, detached from the request
        CG->>St: read chart-content blob back
        CG->>CG: helmchart.ParseArchive (extract Chart.yaml)
        CG->>St: write chart bytes at the classic (name-scoped) storage key
        CG->>HC: UpsertChart(registry, name, version, digest)
        Note over CG: chart is now `helm repo update`-visible too
    end
```

## Virtual registry: classic upload + `helm repo add`/`update`/`install` (with OCI sync)

Classic repos have no client-native push protocol, so upload goes through
cachegate's own admin API instead of a `helm` subcommand.

```mermaid
sequenceDiagram
    participant Op as Operator/CI (curl)
    participant Helm as helm CLI
    participant CG as cachegate
    participant HC as helmchart.Store
    participant MT as manifesttag.Store
    participant St as storage / tenant bucket

    Op->>CG: POST /helm-registries/{id}/charts (multipart chart=@x.tgz, Bearer)
    CG->>CG: helmchart.ParseArchive + sha256
    CG->>St: PutDirect chart bytes (name-scoped key)
    CG->>HC: UpsertChart(registry, name, version, digest)
    CG-->>Op: 201 chart

    par best-effort, detached from the request
        CG->>CG: marshal Chart.yaml -> synthetic config blob
        CG->>St: write config blob + synthesized OCI manifest
        CG->>MT: UpsertTag(registry, repository=name, version, manifestDigest)
        Note over CG: chart is now `helm pull oci://...`-able too
    end

    Note over Helm,CG: helm repo add stores credentials locally — no request yet

    Helm->>CG: GET /index.yaml (Basic user:<token>)
    alt indexCache hit (< 10s old)
        CG-->>Helm: 200 cached YAML
    else
        CG->>HC: ListCharts(registry)
        CG->>CG: build index.yaml, cache it
        CG-->>Helm: 200 YAML
    end

    Helm->>CG: GET /charts/mychart/0.1.0.tgz (Basic)
    CG->>HC: GetChart(registry, name, version)
    alt presigning store configured
        CG-->>Helm: 307 Location: <presigned bucket URL>
    else
        CG->>St: GetDirect
        CG-->>Helm: 200 (streamed)
    end
```

## Registry deletion

GC runs synchronously, *before* the rows it needs as its worklist are
removed — the one place this ecosystem's GC isn't detached/best-effort,
because there's no "orphan check" needed once the registry itself is
gone.

```mermaid
sequenceDiagram
    participant Op as Operator (curl, Bearer)
    participant CG as cachegate
    participant MT as manifesttag.Store
    participant HC as helmchart.Store
    participant St as storage / tenant bucket
    participant DB as helm_registries row

    Op->>CG: DELETE /helm-registries/{id}
    CG->>DB: GetRegistry
    CG->>MT: ListTags(registry)
    loop each unique (repository, digest)
        CG->>St: read manifest, delete every blob it references
        CG->>St: delete the manifest itself
    end
    CG->>HC: ListCharts(registry)
    loop each unique (name, content_digest)
        CG->>St: delete the chart blob
    end
    CG->>DB: DeleteRegistry (cascades hostname claim, tags, charts rows)
    CG-->>Op: 204
```
