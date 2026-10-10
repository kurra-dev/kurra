SET statement_timeout = 0;

-- The manifests a verified image index lists. cosign signs a multi-platform
-- image's index, not each platform's manifest, so a manifest with no signature
-- of its own is vouched for by the signed index that names its digest.
-- Scoped to the mirror registry, which belongs to one tenant.
CREATE TABLE oci_signed_children (
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id   uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    repo          text NOT NULL,
    child_digest  text NOT NULL,
    parent_digest text NOT NULL,
    signer        text NOT NULL DEFAULT '',
    noted_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, repo, child_digest)
);
