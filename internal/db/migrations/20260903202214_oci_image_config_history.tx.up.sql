SET statement_timeout = 0;

-- An image config blob's "history" array — the per-layer record of what
-- command produced it (build instruction, author, comment, and whether
-- the instruction produced a layer at all — e.g. ENV/CMD don't). This is
-- the same wire-format field github.com/P3GLEG/Whaler reads to recover a
-- Dockerfile-shaped view of an image; kurra extracts it itself (not
-- Whaler's code, which is separately licensed) the moment it actually
-- sees a config blob's bytes cross the wire — see
-- internal/api/oci_image_history.go.
--
-- Keyed by config_digest, not manifest_digest: history is a property of
-- the config blob's own content, which is what's actually
-- digest-addressed here, mirroring oci_manifest_entries' content-addressed
-- write-once posture. name is still carried alongside it (redundant with
-- the digest, same as oci_manifest_entries) for consistency with every
-- other OCI bookkeeping table's identity key.
CREATE TABLE oci_image_config_history (
    id            bigserial PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id   uuid NOT NULL REFERENCES oci_upstreams(id) ON DELETE CASCADE,
    ecosystem     text NOT NULL,
    name          text NOT NULL,
    config_digest text NOT NULL,
    position      int NOT NULL,
    created       text NOT NULL DEFAULT '',
    created_by    text NOT NULL DEFAULT '',
    author        text NOT NULL DEFAULT '',
    comment       text NOT NULL DEFAULT '',
    empty_layer   boolean NOT NULL DEFAULT false
);

CREATE UNIQUE INDEX oci_image_config_history_identity_key ON oci_image_config_history
    (tenant_id, upstream_id, ecosystem, name, config_digest, position);

-- Lets a first-time blob GET cheaply recognize "this digest is a known
-- manifest config" (internal/api/oci_image_history.go's
-- maybeRecordOCIImageHistory) without a table scan — oci_manifest_entries
-- had no index reachable by digest alone before this, only by
-- manifest_digest.
CREATE INDEX oci_manifest_entries_digest_idx ON oci_manifest_entries
    (tenant_id, upstream_id, ecosystem, name, digest, role);
