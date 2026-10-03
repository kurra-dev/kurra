SET statement_timeout = 0;

-- One row per tenant-hosted virtual Helm registry: kurra is the origin for
-- this content, there's no upstream_host to mirror. One hostname serves both
-- the OCI (/v2/...) and classic (/index.yaml, /charts/...) protocols for the
-- registry. The hostname is also claimed in registry_hostname_claims, which
-- it shares with oci_upstreams.
-- IF NOT EXISTS because a database that predates this migration already has
-- these tables.
CREATE TABLE IF NOT EXISTS helm_registries (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    hostname   text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE INDEX IF NOT EXISTS idx_helm_registries_tenant ON helm_registries(tenant_id);

-- OCI tag->digest index: what makes tag-addressed push/pull possible for a
-- tenant-hosted registry (a mirror always defers tag resolution live to its
-- real upstream; a virtual registry has no upstream to defer to). Populated
-- only by `helm push oci://...` against this registry.
CREATE TABLE IF NOT EXISTS helm_chart_tags (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    registry_id uuid NOT NULL REFERENCES helm_registries(id) ON DELETE CASCADE,
    repository  text NOT NULL,
    tag         text NOT NULL,
    digest      text NOT NULL,
    media_type  text NOT NULL DEFAULT '',
    size_bytes  bigint NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, repository, tag)
);
CREATE INDEX IF NOT EXISTS idx_helm_chart_tags_registry_repo ON helm_chart_tags(registry_id, repository);

-- Classic index.yaml catalog: one row per (name, version) uploaded through
-- the classic multipart chart-upload endpoint or synced from an OCI push.
CREATE TABLE IF NOT EXISTS helm_charts (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    registry_id    uuid NOT NULL REFERENCES helm_registries(id) ON DELETE CASCADE,
    name           text NOT NULL,
    version        text NOT NULL,
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    app_version    text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    metadata       jsonb NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name, version)
);
CREATE INDEX IF NOT EXISTS idx_helm_charts_registry ON helm_charts(registry_id);
