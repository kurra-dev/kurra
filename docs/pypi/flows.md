# PyPI: API flows

## Mirror

```mermaid
sequenceDiagram
    participant Pip as pip
    participant CG as kurra
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Den as reservations.Denier
    participant Idx as the registry's upstream (pypi.org)
    participant Files as the file host (files.pythonhosted.org)

    Pip->>CG: GET /pypi/pypi/simple/left-pad/ (Basic x:<token>, Accept)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>CG: ResolveRegistry(slug "pypi") -> mirror row
    CG->>Den: MirrorDenied(tenant, pypi, "left-pad")
    Den-->>CG: allowed (a denial is a 403 here)
    CG->>CG: negotiate Accept (406 when nothing is acceptable)
    CG->>Idx: GET <upstream_url>/simple/left-pad/ (JSON, then HTML; credential if referenced)
    Idx-->>CG: PEP 691 JSON or PEP 503 HTML
    CG->>CG: parse, rewrite every file's url -> <base URL>/pypi/pypi/files/left-pad/https/<host>/<path>
    CG-->>Pip: 200 JSON or HTML as negotiated, Vary: Accept

    Pip->>CG: GET /pypi/pypi/files/left-pad/https/files.pythonhosted.org/packages/<hash>/left_pad-1.3.0-py3-none-any.whl
    CG->>CG: filename must belong to project left-pad (else 404)
    CG->>Den: MirrorDenied for every project the filename could be
    CG->>GW: blocklist and reputation for every other project the filename could be
    CG->>GW: FetchWithAdapterAndMode(artifact scoped to the registry)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        GW->>GW: resolve the registry's upstream credential (fails closed)
        opt the in-memory index copy does not list the file
            GW->>Idx: revalidate the project's index once; unlisted is a 404
        end
        opt host is not the upstream's own
            GW->>Idx: the project's index must name the host
        end
        GW->>Files: GET /packages/<hash>/left_pad-1.3.0-py3-none-any.whl (no credential)
        Files-->>GW: file bytes
        GW->>GW: write under the registry's storage prefix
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
        CG->>DB: finalize: lock release, pending -> ready (claim reaped: 503)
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

## Redirect delivery

With delivery mode `redirect`, a wheel or sdist `GET` on a mirror or hosted
registry is answered with a `307` instead of the bytes. Index pages,
`.metadata` and `HEAD` requests never redirect.

```mermaid
sequenceDiagram
    participant Pip as pip / uv
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Pip->>CG: GET /pypi/team/files/my-package/my_package-1.0-py3-none-any.whl (Basic)
    CG->>CG: authenticate, governance, cached or published, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Pip: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Pip->>S: GET presigned URL (no Authorization)
    S-->>Pip: 200 file bytes
    Pip->>Pip: check the hash from the index
```
