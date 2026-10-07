# Maven: API flows

## Mirror: resolve a dependency

```mermaid
sequenceDiagram
    participant Mvn as mvn / wagon-http
    participant CG as kurra
    participant TS as auth.TokenStore
    participant RR as registries.Resolver
    participant GW as cache.Gateway
    participant Up as repo1.maven.org

    Mvn->>CG: GET /maven/maven-central/com/google/code/gson/gson/maven-metadata.xml
    CG-->>Mvn: 401 + WWW-Authenticate: Basic
    Mvn->>CG: same request with Basic x:<token>
    CG->>TS: VerifyToken(password)
    TS-->>CG: Principal
    CG->>RR: ResolvePath(tenant, maven, "maven-central")
    RR-->>CG: mirror registry (upstream_url, upstream_credential_id)
    CG->>CG: deny list: raw directories as group and as groupId:artifactId (403 if reserved or ever hosted)
    CG->>GW: FetchMetadataLiveThrottled(artifact scoped to the registry)
    opt upstream_credential_id set
        GW->>GW: resolve the shared upstream credential (502 if it cannot be)
    end
    alt inside a throttle window
        GW-->>CG: stale copy, or 429 + Retry-After without a request
    else
        GW->>Up: GET <upstream_url>/com/google/code/gson/gson/maven-metadata.xml
        Up-->>GW: metadata XML (no rewriting needed)
    end
    CG-->>Mvn: 200 (proxied verbatim, marked stale when it is a stale copy)

    Mvn->>CG: GET /maven/maven-central/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
    CG->>CG: deny list, then mavenParsePath -> name "com.google.code.gson:gson", version "2.10.1"
    CG->>GW: FetchWithAdapterAndMode(artifact, adapter built from the registry row)
    alt cache hit
        GW-->>CG: bytes from <registry-id>/... in storage
    else cache miss
        GW->>Up: GET <upstream_url>/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom (with the credential, if any)
        Up-->>GW: file bytes (a 429 or 503 opens a throttle window)
        GW->>GW: write to <registry-id>/... in storage
    end
    CG-->>Mvn: 200 file bytes
    CG->>CG: record usage
```

## Redirect delivery

With delivery mode `redirect`, a jar or other artifact file `GET` on a mirror or
hosted registry is answered with a `307` instead of the bytes. POMs, checksum
files, signatures, `maven-metadata.xml` and `HEAD` requests never redirect.

```mermaid
sequenceDiagram
    participant Mvn as mvn
    participant CG as kurra
    participant S as tenant bucket (public endpoint)

    Mvn->>CG: GET /maven/releases/org/acme/lib/1.0/lib-1.0.jar (Basic)
    CG->>CG: authenticate, refuse a reserved group, cached or deployed, size >= KURRA_REDIRECT_MIN_BYTES
    CG-->>Mvn: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Mvn->>S: GET presigned URL (no Authorization)
    S-->>Mvn: 200 jar bytes
    Mvn->>CG: GET lib-1.0.jar.sha1 (streamed by kurra)
    CG-->>Mvn: 200 checksum
```

## Hosted: `mvn deploy` of a release

Maven uploads the POM first, then the remaining files in parallel (each followed
by its checksums), reads the existing `maven-metadata.xml` (a 404 on a first
deploy) and uploads the merged one last.

```mermaid
sequenceDiagram
    participant Mvn as mvn deploy
    participant CG as kurra (internal/mavenhosted)
    participant DB as mavenpackage.Store
    participant S3 as storage

    Mvn->>CG: PUT /maven/releases/com/acme/billing/1.0.0/billing-1.0.0.pom (Basic)
    CG->>CG: license, path and version policy, spool + hash
    CG->>DB: ClaimFile (package, staged version, pending file; lease = this token)
    CG->>S3: write <registry-id>/maven/blobs/sha256/<digest>
    CG->>DB: CompleteFile
    CG-->>Mvn: 201
    Mvn->>CG: PUT ...billing-1.0.0.pom.sha1
    CG->>DB: GetFile, compare with the computed sha1
    CG-->>Mvn: 201 (discarded)
    Mvn->>CG: PUT ...billing-1.0.0.jar (+ checksums, in parallel)
    CG-->>Mvn: 201
    Mvn->>CG: GET /maven/releases/com/acme/billing/maven-metadata.xml
    CG-->>Mvn: 404 (nothing available yet)
    Mvn->>CG: PUT /maven/releases/com/acme/billing/maven-metadata.xml
    CG->>DB: CommitVersions (this principal's staged versions the document lists)
    DB-->>CG: 1.0.0 ready
    CG-->>Mvn: 201 (available: 1.0.0)
    Note over CG,DB: files and metadata are served from now on
```

## Hosted: a rebuilt re-run and a second pipeline

A deploy that died after the POM is re-run: the same principal replaces its
staged files (identical files are a 201 that writes nothing) and commits. Another
principal's `PUT` to the same staged version is a 409 until the lease expires.

```mermaid
sequenceDiagram
    participant A as pipeline A (token a)
    participant B as pipeline B (token b)
    participant CG as kurra
    participant DB as mavenpackage.Store

    A->>CG: PUT .../1.0.0/billing-1.0.0.pom
    CG->>DB: ClaimFile (lease: a, one hour)
    CG-->>A: 201 (the deploy then dies)
    B->>CG: PUT .../1.0.0/billing-1.0.0.jar
    CG->>DB: ClaimFile
    DB-->>CG: ErrLeaseHeld
    CG-->>B: 409 version being deployed by another principal
    A->>CG: PUT .../1.0.0/billing-1.0.0.pom (rebuilt)
    CG->>DB: ClaimFile (replaces the staged file)
    CG-->>A: 201
    A->>CG: PUT jar, then maven-metadata.xml
    CG->>DB: CommitVersions
    CG-->>A: 201 (available: 1.0.0)
```

## Hosted: a snapshot build

```mermaid
sequenceDiagram
    participant Mvn as mvn deploy
    participant CG as kurra
    participant DB as mavenpackage.Store

    Mvn->>CG: GET .../1.0-SNAPSHOT/maven-metadata.xml
    CG-->>Mvn: 404 (first build) or the latest ready build
    Mvn->>CG: PUT .../1.0-SNAPSHOT/billing-1.0-20260101.120000-3.jar (+ pom, checksums)
    CG->>DB: ClaimFile (build 20260101.120000-3 staged, lease = this token)
    CG-->>Mvn: 201
    Mvn->>CG: PUT .../1.0-SNAPSHOT/maven-metadata.xml (names build 3)
    CG->>DB: CommitSnapshotBuild
    DB-->>CG: build ready, version ready
    CG-->>Mvn: 201
    Mvn->>CG: PUT .../billing/maven-metadata.xml (lists 1.0-SNAPSHOT)
    CG-->>Mvn: 201
```
