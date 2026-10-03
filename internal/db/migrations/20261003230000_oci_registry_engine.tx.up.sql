SET statement_timeout = 0;

-- Metadata of hosted OCI registries. Blob and manifest bytes live in the
-- tenant bucket under the registry's key prefix; these tables say which
-- digests exist, which repositories link them, and what the tags point at.
-- Every table carries tenant_id and registry_id, and rows go with the registry.

-- One row per repository, created by the first push into it.
CREATE TABLE oci_repos (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name)
);
CREATE INDEX idx_oci_repos_tenant ON oci_repos(tenant_id);

-- Blobs are stored once per registry; storage_key points at the object.
CREATE TABLE oci_blobs (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    digest      text NOT NULL,
    size        bigint NOT NULL CHECK (size >= 0),
    storage_key text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, digest)
);
CREATE INDEX idx_oci_blobs_tenant ON oci_blobs(tenant_id);

-- A repository can read a blob only through a link, made by pushing the blob
-- or mounting it. touched_at is refreshed whenever the link is used to publish.
CREATE TABLE oci_repo_blobs (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    repo_id     uuid NOT NULL REFERENCES oci_repos(id) ON DELETE CASCADE,
    digest      text NOT NULL,
    linked_at   timestamptz NOT NULL DEFAULT now(),
    touched_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (repo_id, digest),
    FOREIGN KEY (registry_id, digest) REFERENCES oci_blobs(registry_id, digest)
);
CREATE INDEX idx_oci_repo_blobs_digest ON oci_repo_blobs(registry_id, digest);

-- Manifests are stored once per registry, exactly as pushed. subject_digest is
-- the digest named by the manifest's subject; artifact_type is its artifactType
-- or, for an image manifest without one, the config media type.
CREATE TABLE oci_manifests (
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    digest         text NOT NULL,
    media_type     text NOT NULL,
    size           bigint NOT NULL,
    storage_key    text NOT NULL,
    artifact_type  text NOT NULL DEFAULT '',
    subject_digest text,
    annotations    jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, digest)
);
CREATE INDEX idx_oci_manifests_tenant ON oci_manifests(tenant_id);

CREATE TABLE oci_repo_manifests (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    repo_id     uuid NOT NULL REFERENCES oci_repos(id) ON DELETE CASCADE,
    digest      text NOT NULL,
    pushed_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (repo_id, digest),
    FOREIGN KEY (registry_id, digest) REFERENCES oci_manifests(registry_id, digest)
);
CREATE INDEX idx_oci_repo_manifests_digest ON oci_repo_manifests(registry_id, digest);

-- What each manifest names: its config, its layers, or an index's children.
CREATE TABLE oci_manifest_refs (
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id     uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    manifest_digest text NOT NULL,
    ref_kind        text NOT NULL CHECK (ref_kind IN ('config', 'layer', 'child')),
    ref_digest      text NOT NULL,
    PRIMARY KEY (registry_id, manifest_digest, ref_kind, ref_digest),
    FOREIGN KEY (registry_id, manifest_digest) REFERENCES oci_manifests(registry_id, digest) ON DELETE CASCADE
);
CREATE INDEX idx_oci_manifest_refs_ref ON oci_manifest_refs(registry_id, ref_digest);

-- Tags list in byte order, as the Distribution Spec leaves ordering to the registry.
CREATE TABLE oci_tags (
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id     uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    repo_id         uuid NOT NULL REFERENCES oci_repos(id) ON DELETE CASCADE,
    tag             text COLLATE "C" NOT NULL,
    manifest_digest text NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (repo_id, tag),
    FOREIGN KEY (repo_id, manifest_digest) REFERENCES oci_repo_manifests(repo_id, digest)
);

-- Resumable blob uploads. The received bytes sit in chunk objects; hash_state
-- is the marshalled sha256 state over offset_bytes, so a later request resumes
-- the digest without rereading them. A request writing a chunk holds the lease.
CREATE TABLE oci_uploads (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id  uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    repo_id      uuid NOT NULL REFERENCES oci_repos(id) ON DELETE CASCADE,
    offset_bytes bigint NOT NULL DEFAULT 0,
    chunks       integer NOT NULL DEFAULT 0,
    hash_state   bytea,
    lease_token  uuid,
    lease_until  timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);
CREATE INDEX idx_oci_uploads_expiry ON oci_uploads(registry_id, expires_at);
