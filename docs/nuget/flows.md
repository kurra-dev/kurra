# NuGet: API flows

```mermaid
sequenceDiagram
    participant Dn as dotnet/nuget CLI
    participant CG as kurra
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as api.nuget.org

    Dn->>CG: GET /nuget/v3/index.json (Bearer <token>)
    CG->>TS: VerifyToken
    TS-->>CG: Principal
    CG->>Up: GET /v3/index.json (tenant credential if configured)
    Up-->>CG: service index JSON
    CG->>CG: rewrite PackageBaseAddress/* @id -> kurra flat-container route
    CG-->>Dn: 200 rewritten index

    Dn->>CG: GET /nuget/v3-flatcontainer/newtonsoft.json/index.json
    CG->>Up: GET /v3-flatcontainer/newtonsoft.json/index.json
    Up-->>CG: version list JSON (no URLs to rewrite)
    CG-->>Dn: 200 (proxied verbatim)

    Dn->>CG: GET /nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
    CG->>GW: FetchWithMode(artifact, name lowercased)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "nuget"
            GW->>GW: attach credential.Resolved
        end
        GW->>Up: GET /v3-flatcontainer/.../newtonsoft.json.13.0.3.nupkg
        Up-->>GW: package bytes
        GW->>GW: write to storage
    end
    CG-->>Dn: 200 package bytes
    CG->>CG: record usage
```
