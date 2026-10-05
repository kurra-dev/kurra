# Docker / OCI: API flows

## Login, then pull or push

```mermaid
sequenceDiagram
    participant C as docker / crane / skopeo
    participant L as registry listener
    participant H as NewOCIHostHandler
    participant E as hosted engine or mirror

    C->>L: GET https://acme.registry.example.com/v2/
    L->>L: Host -> registry row (404 if unknown or removed)
    L->>H: request with the registry in its context
    H-->>C: 401 + WWW-Authenticate: Bearer realm=".../v2/token"
    C->>H: GET /v2/token (Basic: any user, kurra token)
    H-->>C: 200 {"token": ...}
    C->>H: GET /v2/team/app/manifests/1 (Bearer)
    H->>H: same tenant? oci:pull?
    H->>E: dispatch by kind
    E-->>C: manifest
```

## Push to a hosted registry

```mermaid
sequenceDiagram
    participant C as docker / crane
    participant H as NewOCIHostHandler
    participant O as ocihosted
    participant E as ociregistry engine
    participant S as tenant bucket + oci_* tables
    participant G as governance (audit, usage)

    C->>H: POST /v2/team/app/blobs/uploads/
    H->>O: Serve (same tenant already checked)
    O->>O: oci:publish? hosted-registry license? strict mode: a reservation covers team/app?
    alt missing permission or license, or no reservation covers the repository
        O-->>C: 403 DENIED
        O->>G: hosted.refused
    else allowed
        O->>E: StartUpload
        E-->>C: 202 Location: /v2/team/app/blobs/uploads/<id>
        C->>O: PATCH chunks, PUT ?digest=sha256:...
        O->>E: append, finish (digest and size verified)
        E->>S: object under <registry id>/oci/blobs/..., link in the repository
        C->>O: HEAD blob (already there?), PUT /v2/team/app/manifests/1
        O->>E: PutManifest (referenced blobs must exist in the repository)
        E->>S: manifest object + tag, one transaction
        E-->>C: 201 Docker-Content-Digest
        O->>G: hosted.publish team/app@1
        O->>O: record team/app in the ever-hosted record
    end
```

A blob is stored once per registry; each repository that pushed or mounted it
holds a link, so one layer pushed to two repositories is one object and a
repository cannot read a blob it has no link to.

## Pull through a mirror

```mermaid
sequenceDiagram
    participant Docker as docker CLI
    participant H as NewOCIHostHandler
    participant GW as cache.Gateway
    participant Q as quota.Store (Valkey or in-memory)
    participant Up as upstream registry

    Docker->>H: GET /v2/library/alpine/manifests/sha256:<digest>
    H->>H: repository reserved? (explicit reservations only)
    H->>GW: FetchWithAdapterAndMode(artifact scoped to the mirror registry)
    GW->>Q: Get(quota key: the mirror's credential, else the shared anonymous budget)
    alt already known exhausted
        Q-->>GW: exhausted
        GW-->>H: ErrUpstreamQuotaExhausted
        H-->>Docker: 429 TOOMANYREQUESTS + Retry-After (anonymous Docker Hub: add a credential) (no upstream call made)
    else not exhausted / unknown
        GW->>Up: GET /v2/library/alpine/manifests/sha256:<digest> (referenced credential, else anonymous)
        Up-->>GW: response + RateLimit-* headers
        GW->>Q: Set(parsed quota snapshot)
        GW->>GW: write to storage (cache hit next time)
        GW-->>H: manifest bytes
        H-->>Docker: 200 (Content-Type sniffed, Docker-Content-Digest set)
    end
```

A tag-addressed manifest, `tags/list` and referrers are fetched live (a
conditional request each time) and never stored as artifacts; the last good
answer is kept in memory and served with `Warning` and `Age` headers when the
upstream fails, and the manifest a tag resolved to is stored under its digest.
A blob GET is a `307` to a presigned bucket URL when the resolved store
supports it. See [Mirror registries](README.md#mirror-registries).
