SET statement_timeout = 0;

-- A Helm chart's Chart.yaml-derived fields, decoded from its manifest's
-- config blob (application/vnd.cncf.helm.config.v1+json) — the Helm OCI
-- Support spec defines that blob's content as literally Chart.yaml
-- marshaled to JSON, so this is real data already crossing the wire on
-- every chart pull, just not parsed out until now. See
-- internal/api/oci_helm_chart_metadata.go.
--
-- Keyed by config_digest, not manifest_digest, name mirroring
-- oci_image_config_history's own reasoning: metadata is a property of
-- the config blob's own content, which is what's actually
-- digest-addressed here — write-once, content-addressed, same posture as
-- that table. maintainers/dependencies are jsonb rather than child
-- tables, same "not independently queried" call the settings jsonb
-- columns already made elsewhere (organizations.settings).
CREATE TABLE oci_helm_chart_metadata (
    id            bigserial PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id   uuid NOT NULL REFERENCES oci_upstreams(id) ON DELETE CASCADE,
    ecosystem     text NOT NULL,
    name          text NOT NULL,
    config_digest text NOT NULL,
    chart_version text NOT NULL DEFAULT '',
    app_version   text NOT NULL DEFAULT '',
    description   text NOT NULL DEFAULT '',
    maintainers   jsonb NOT NULL DEFAULT '[]',
    dependencies  jsonb NOT NULL DEFAULT '[]'
);

CREATE UNIQUE INDEX oci_helm_chart_metadata_identity_key ON oci_helm_chart_metadata
    (tenant_id, upstream_id, ecosystem, name, config_digest);
