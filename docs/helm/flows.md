# Helm: API flows

## Login, then pull or push

`helm registry login <slug>.<registry base domain>` and the OCI clients behind it
authenticate the way Docker clients do (see [auth.md](auth.md)): an
unauthenticated `GET /v2/` is answered `401` with a bearer challenge whose realm
is the same host's `/v2/token`, which echoes the verified kurra token back.

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant K as kurra (registry listener)
    participant TS as auth.TokenStore

    Helm->>K: GET /v2/ (no Authorization)
    K-->>Helm: 401 WWW-Authenticate: Bearer realm=".../v2/token", service="<host>"
    Helm->>K: GET /v2/token (Basic user:<kurra-token>)
    K->>TS: VerifyToken(password)
    K-->>Helm: 200 {token}
    Helm->>K: GET /v2/ Authorization: Bearer <token>
    K-->>Helm: 200
```

## Push to a hosted registry: `helm push chart.tgz oci://<host>/charts`

Helm uploads the config, the chart and (when a `.prov` sits next to it) the
provenance file as blobs, then puts the manifest by digest and again under the
version tag. Every manifest put goes through the registry's gate, which holds
Helm's rules; the version is recorded, and so published, when its tag is.

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant K as kurra
    participant E as OCI engine
    participant G as Helm gate
    participant H as helm_chart_* tables
    participant T as tombstones

    Helm->>K: POST /v2/charts/mychart/blobs/uploads/ (x3), PUT ?digest= (x3)
    K->>K: helm:publish, license, strict mode (chart name "mychart")
    K->>E: store blobs under the registry's prefix
    Helm->>K: PUT /v2/charts/mychart/manifests/sha256:<manifest>
    K->>E: PutManifest
    E->>G: CheckManifest (blobs exist, nothing stored yet)
    G->>E: read the config blob and the chart's Chart.yaml
    G->>G: name = last repository component, semver version, tag = version
    G->>H: chart name bound to another repository? other chart layer for this version? provenance dropped?
    G->>T: version removed?
    G-->>E: ok / 400 or 409
    E->>E: store the manifest
    Helm->>K: PUT /v2/charts/mychart/manifests/1.0.0 (the same manifest)
    K->>E: PutManifest, same checks, then the tag
    E->>G: ManifestStored
    G->>H: Record (binds the name, adds the version)
    K->>K: audit hosted.publish, record the chart name as ever hosted
    K-->>Helm: 201
```

## Upload without OCI: classic repository and admin API

`POST /helm/<slug>/api/charts` and the admin `POST .../helm-charts` read the
chart (and `.prov`), refuse names that are not valid OCI repository names and
then push through the same engine and gate: the config blob is the chart's
`Chart.yaml` as JSON, the manifest has no creation time (the same chart gives the
same manifest), it goes in by digest and under the version tag, in the chart
name's repository (its own name if the name is new).

## `helm repo add`, `update`, `install`

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant K as kurra (API host)
    participant H as helm_chart_versions
    participant E as OCI engine

    Note over Helm: helm repo add sends Basic with every request
    Helm->>K: GET /helm/<slug>/index.yaml
    K->>H: live versions (newest push per version, tag still points at it, manifest not removed)
    K-->>Helm: 200 index.yaml (urls: charts/<name>/<name>-<version>.tgz, digest, metadata)
    Helm->>K: GET /helm/<slug>/charts/<name>/<name>-<version>.tgz
    K->>H: live version
    K->>E: open the chart layer
    K-->>Helm: 200 (streamed; no redirect)
    Helm->>K: GET .../<name>-<version>.tgz.prov (only with --verify or --prov)
    K-->>Helm: 200 provenance, or 404
```

## Classic mirror: `helm repo update` and `helm install` through a mirror

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant K as kurra (API host)
    participant D as reservations
    participant I as rewritten index (cache)
    participant S as bucket (registry prefix)
    participant U as upstream repository

    Helm->>K: GET /helm/<slug>/index.yaml
    K->>U: GET index.yaml (If-None-Match, mirror's credential)
    U-->>K: 200 or 304 (or an outage: the last good copy is served, marked stale)
    K->>I: parsed and rewritten once per upstream document
    K->>D: which chart names are reserved?
    opt merge_pruned_versions
        K->>S: list helm-entries/ (cached versions and their entries)
    end
    K-->>Helm: 200 index.yaml (urls: charts/<name>/<name>-<version>.tgz)
    Helm->>K: GET /helm/<slug>/charts/<name>/<name>-<version>.tgz
    K->>D: is the chart name reserved? (403)
    K->>S: cached?
    alt cached
        K-->>Helm: 200 from storage, the upstream is not asked
    else miss
        K->>I: the entry's URL and digest
        K->>U: GET the entry's URL (credential only on the repository's own origin and port)
        K->>K: sha256 equals the entry's digest? (502 and nothing cached if not)
        K->>S: store the chart and helm-entries/<name>/<version>.json
        K-->>Helm: 200
    end
```

## Redirect delivery

With delivery mode `redirect`, a blob `GET` on a Helm OCI registry (hosted or
mirror) is answered with a `307` instead of the bytes. Manifests and `HEAD`
requests never redirect. Classic chart repositories are proxy only: their charts
always stream, as in the flows above.

```mermaid
sequenceDiagram
    participant Helm as helm CLI
    participant K as kurra (registry hostname)
    participant S as tenant bucket (public endpoint)

    Helm->>K: GET /v2/charts/mychart/blobs/sha256:<digest> (Bearer)
    K->>K: same tenant? helm:pull? chart name reserved?
    K->>K: blob stored, size >= KURRA_REDIRECT_MIN_BYTES
    K-->>Helm: 307 Location: https://storage.example.com/bucket/key?X-Amz-... (Cache-Control: no-store)
    Helm->>S: GET presigned URL (no Authorization)
    S-->>Helm: 200 blob bytes
```

## Remove, restore, purge

```mermaid
sequenceDiagram
    participant C as helm client, ChartMuseum client or admin
    participant K as kurra
    participant E as OCI engine
    participant T as tombstones

    C->>K: DELETE /v2/charts/mychart/manifests/1.0.0 (or DELETE /helm/<slug>/api/charts/mychart/1.0.0, or admin remove)
    K->>K: helm:delete
    K->>E: soft-remove the manifest (its tags go with it)
    K->>E: soft-remove every other manifest of the version
    K->>T: add "removed" (chart name, canonical version)
    K-->>C: 202 / 200
    Note over K: the version is 404 on the index, downloads and pulls at once
    C->>K: admin restore (within retention_days)
    K->>E: restore every manifest, with its tags
    K->>T: clear the tombstone
    C->>K: admin purge, or garbage collection after the retention period
    K->>E: delete the manifests for good
    K->>T: tombstone becomes "purged", permanent
```

## Registry removal

Removing a registry (`DELETE /registries/{id}`) soft-deletes it: it serves
nothing and can be restored within its retention period. After that its storage
prefix is deleted, then its chart and engine rows, and the slug stays used for
good.
