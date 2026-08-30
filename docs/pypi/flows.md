# PyPI — API flows

```mermaid
sequenceDiagram
    participant Pip as pip
    participant CG as cachegate
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Idx as pypi.org
    participant Files as files.pythonhosted.org

    Pip->>CG: GET /pypi/simple/left-pad/ (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>Idx: GET /simple/left-pad/ (Accept: pypi.simple.v1+json)
    Idx-->>CG: PEP 691 JSON document
    CG->>CG: rewrite every file's url -> /pypi/files/left-pad/...
    CG-->>Pip: 200 rewritten document

    Pip->>CG: GET /pypi/files/left-pad/<hash>/left_pad-1.3.0-py3-none-any.whl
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
