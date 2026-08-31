# Docker / OCI — data model

```mermaid
erDiagram
    TENANTS ||--o{ OCI_UPSTREAMS : owns
    OCI_UPSTREAMS |o--|| REGISTRY_HOSTNAME_CLAIMS : "claims (write-path only)"
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure, per upstream"

    OCI_UPSTREAMS {
        uuid id PK
        uuid tenant_id FK
        text name
        text hostname UK "matched against request Host"
        text upstream_host "the real registry, e.g. registry-1.docker.io"
        text ecosystem "docker or helm — a label, not a routing key"
        timestamptz created_at
    }
    REGISTRY_HOSTNAME_CLAIMS {
        text hostname PK
        uuid tenant_id FK
        timestamptz created_at
    }
    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "docker"
        text upstream_id FK "scoped to one oci_upstreams row, unlike the 7 fixed-upstream ecosystems"
        text scheme "bearer / basic / raw"
        bytea secret_encrypted "AES-256-GCM"
    }
```

`registry_hostname_claims` is the same shared ledger [Helm's virtual
registries](../helm/data-model.md) claim from — a hostname belongs to at
most one of `oci_upstreams` or `helm_registries` at a time. See that
file's "Reading this" section for why the diagram there shows both
relationships without implying a hostname claims both simultaneously.

## Docker Hub quota — not a Postgres table

`cache.UpstreamQuota`'s snapshot (`Limit`, `Remaining`, `ResetAt`,
`ObservedAt`) — a real implementation is an enterprise-only capability —
lives in **Valkey** (`quota.ValkeyStore`) or an in-memory map
(`quota.MemStore`, single-replica/test posture), never in
Postgres — it's a short-lived, best-effort cache of Docker Hub's own
signal, not durable state kurra is the source of truth for. Keyed by
`"dockerhub-quota:" + tenantID + ":" + upstreamHost`
(`cache.quotaKey`) — unambiguous per tenant+upstream since kurra's
outbound fetch is scoped that way already (see
[auth.md](auth.md)). A lookup failure fails open (treated as "nothing
observed yet"), since this is a proactive optimization, not a hard
limiter. A real `cache.UpstreamQuota` implementation is enterprise-only
— see the architecture doc's "Extending kurra" section.

Manifest/blob bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"docker", Name:<repository>,
Path:"manifests/"+digest or "blobs/"+digest,
UpstreamID:<oci_upstreams.id>}.CacheKey()` — `UpstreamID` is what lets
two tenants' independently-configured `"docker"`-labelled upstreams
share the ecosystem name without colliding in storage or in the
per-upstream rate limiter.
