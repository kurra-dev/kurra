SET statement_timeout = 0;

-- OCI protocol structure kurra has never persisted: which tag currently
-- points at which manifest digest, and what a manifest is made of
-- (config/layers, or child manifests for a multi-arch index). Neither
-- lives in cached_artifacts — a tag-addressed manifest pull is always
-- live-proxied and never cached (see internal/api/oci.go's
-- ociProxyGetAuthenticated), so most real-world pulls (`docker pull
-- foo:latest`) leave no cached_artifacts row for the manifest at all,
-- only for the blobs it references. See the architecture doc's OCI-push
-- section, which already flags the missing tag->digest index as a gap.
--
-- Both tables are tenant-scoped from the start per CLAUDE.md, and
-- upstream_id is NOT NULL (unlike cached_artifacts.upstream_id, which is
-- nullable because non-OCI ecosystems don't have the concept at all) —
-- every row here only ever comes from an OCI adapter, which always knows
-- its upstream.
CREATE TABLE oci_image_tags (
    id              bigserial PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id     uuid NOT NULL REFERENCES oci_upstreams(id) ON DELETE CASCADE,
    ecosystem       text NOT NULL,
    name            text NOT NULL,
    tag             text NOT NULL,
    manifest_digest text NOT NULL,
    media_type      text NOT NULL DEFAULT '',
    resolved_at     timestamptz NOT NULL DEFAULT now()
);

-- One row per (repo, tag) — a tag is mutable and gets re-resolved (and
-- upserted) on every pull, unlike oci_manifest_entries below.
CREATE UNIQUE INDEX oci_image_tags_identity_key ON oci_image_tags (tenant_id, upstream_id, ecosystem, name, tag);

-- One row per (config|layer|child-manifest) entry a manifest/index
-- references, recorded once per manifest_digest and never updated after
-- — manifest content is digest-addressed, so an existing row's bytes
-- (and therefore its structure) can never legitimately change. role
-- distinguishes what the entry is: 'config' (exactly one per manifest),
-- 'layer' (one per filesystem layer), or 'manifest' (a multi-arch
-- index's per-platform child, in which case platform is populated and
-- size_bytes/media_type describe that child manifest itself, not a
-- layer). This is the structural index Phase 2 layer-level vulnerability
-- scanning (the product scope doc) needs to attach a finding to a specific
-- layer digest rather than the whole image.
CREATE TABLE oci_manifest_entries (
    id              bigserial PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id     uuid NOT NULL REFERENCES oci_upstreams(id) ON DELETE CASCADE,
    ecosystem       text NOT NULL,
    name            text NOT NULL,
    manifest_digest text NOT NULL,
    role            text NOT NULL,
    position        int NOT NULL,
    digest          text NOT NULL,
    media_type      text NOT NULL DEFAULT '',
    size_bytes      bigint NOT NULL DEFAULT 0,
    platform        text NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX oci_manifest_entries_identity_key ON oci_manifest_entries
    (tenant_id, upstream_id, ecosystem, name, manifest_digest, role, position);
CREATE INDEX oci_manifest_entries_lookup_idx ON oci_manifest_entries
    (tenant_id, upstream_id, ecosystem, name, manifest_digest);
