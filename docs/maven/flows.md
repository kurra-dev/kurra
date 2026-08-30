# Maven — API flows

```mermaid
sequenceDiagram
    participant Mvn as mvn / wagon-http
    participant CG as cachegate
    participant TS as auth.TokenStore
    participant GW as cache.Gateway
    participant Up as repo1.maven.org

    Mvn->>CG: GET /maven/com/google/code/gson/gson/maven-metadata.xml (Basic x:<token>)
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>Up: GET /com/google/code/gson/gson/maven-metadata.xml
    Up-->>CG: metadata XML (no rewriting needed)
    CG-->>Mvn: 200 (proxied verbatim)

    Mvn->>CG: GET /maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
    CG->>CG: mavenParsePath -> name "com.google.code.gson:gson", version "2.10.1"
    CG->>GW: FetchWithMode(artifact)
    alt cache hit
        GW-->>CG: bytes from storage
    else cache miss
        opt tenant credential configured for ecosystem "maven"
            GW->>GW: attach credential.Resolved
        end
        GW->>Up: GET /com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
        Up-->>GW: file bytes
        GW->>GW: write to storage
    end
    CG-->>Mvn: 200 file bytes
    CG->>CG: record usage
```
