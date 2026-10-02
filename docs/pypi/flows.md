# PyPI: API flows

## Mirror

```mermaid
sequenceDiagram
    participant Pip as pip
    participant CG as kurra
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Idx as pypi.org
    participant Files as files.pythonhosted.org

    Pip->>CG: GET /pypi/pypi/simple/left-pad/ (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>CG: ResolveRegistry(slug "pypi") -> mirror
    CG->>Idx: GET /simple/left-pad/ (Accept: pypi.simple.v1+json)
    Idx-->>CG: PEP 691 JSON document
    CG->>CG: rewrite every file's url -> <base URL>/pypi/pypi/files/left-pad/...
    CG-->>Pip: 200 rewritten document

    Pip->>CG: GET /pypi/pypi/files/left-pad/<hash>/left_pad-1.3.0-py3-none-any.whl
    CG->>GW: FetchWithMode(artifact)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "pypi"
            GW->>GW: attach credential.Resolved
        end
        GW->>Files: GET /<hash>/left_pad-1.3.0-py3-none-any.whl
        Files-->>GW: file bytes
        GW->>GW: write to storage
    end
    CG-->>Pip: 200 file bytes
    CG->>CG: record usage
```

## Hosted: upload

```mermaid
sequenceDiagram
    participant Tw as twine
    participant CG as kurra
    participant DB as pypipackage.Store
    participant S as storage.Store

    Tw->>CG: POST /pypi/team/legacy/ (multipart, Basic __token__:<token>)
    CG->>CG: ResolveRegistry(slug "team") -> hosted, check pypi:publish
    CG->>CG: license check (hosted-registry)
    CG->>CG: stream content to a temp file, hashing as it goes (413 over the limit)
    CG->>CG: validate form, filename, version, digests; read wheel METADATA
    CG->>DB: claim: lock project + release, insert pending file row
    alt same file already ready, same sha256
        DB-->>CG: identical
        CG-->>Tw: 200 (nothing written)
    else different bytes / removed filename / removed release / second sdist
        DB-->>CG: refused
        CG-->>Tw: 400 / 403
    else another upload holds the claim
        DB-->>CG: pending
        CG-->>Tw: 503 Retry-After
    else claimed
        CG->>S: write <registry-id>/pypi/blobs/sha256/<sha256> (+ .metadata)
        CG->>DB: finalize: lock release, pending -> ready
        CG-->>Tw: 200
    end
```

## Hosted: install

```mermaid
sequenceDiagram
    participant Pip as pip / uv
    participant CG as kurra
    participant DB as pypipackage.Store
    participant S as storage.Store

    Pip->>CG: GET /pypi/team/simple/my-package/ (Accept: PEP 691 JSON)
    CG->>DB: GetPackage, ListFiles (ready only)
    CG-->>Pip: 200 index, file urls <base URL>/pypi/team/files/my-package/...
    Pip->>CG: GET /pypi/team/files/my-package/<filename>
    CG->>DB: GetFile (ready only)
    CG->>S: read the content-addressed key
    CG-->>Pip: 200 bytes
```

A miss anywhere in the hosted flows is a 404; pypi.org is never contacted.
