SET statement_timeout = 0;

-- Hosted apk registries: the .apk packages uploaded to a hosted registry, the
-- repositories (branch, repo, architecture) they are listed in, and the
-- APKINDEX snapshots generated for each. kurra generates the index but never
-- signs: with tenant signing a snapshot is served only once the tenant uploads
-- a signature of its content that verifies against a key registered on the
-- registry.

-- One row per .apk. An architecture is part of a package's identity: the same
-- name and version built for two architectures is two rows.
CREATE TABLE apk_packages (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id   uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name          text NOT NULL,
    -- Version as written in .PKGINFO, revision included, and its canonical form
    -- (internal/tombstones.CanonicalVersion).
    version       text NOT NULL,
    version_key   text NOT NULL,
    arch          text NOT NULL,
    -- The C: value of the package's index entry: Q1 and the base64 SHA-1 of
    -- the control segment.
    checksum      text NOT NULL,
    sha256        text NOT NULL,
    size_bytes    bigint NOT NULL,
    storage_key   text NOT NULL,
    -- Name of the key that signed the package, empty if unsigned.
    signature_key text NOT NULL DEFAULT '',
    -- JSON of the index entry fields the APKINDEX is rendered from.
    entry         jsonb NOT NULL,
    published_by  text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name, version_key, arch)
);
CREATE INDEX idx_apk_packages_tenant ON apk_packages(tenant_id);
CREATE INDEX idx_apk_packages_registry ON apk_packages(registry_id, name);

-- A repository (the index unit) exists once something was listed in it.
-- generation counts the changes to what it lists, and a snapshot records the
-- generation it was built at. The row is also the lock that orders changes and
-- snapshots of one index.
CREATE TABLE apk_repos (
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    branch      text NOT NULL,
    repo        text NOT NULL,
    arch        text NOT NULL,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    generation  bigint NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, branch, repo, arch)
);
CREATE INDEX idx_apk_repos_tenant ON apk_repos(tenant_id);

-- A package listed in a repository. A package may be listed in several.
CREATE TABLE apk_repo_packages (
    registry_id uuid NOT NULL,
    branch      text NOT NULL,
    repo        text NOT NULL,
    arch        text NOT NULL,
    package_id  uuid NOT NULL REFERENCES apk_packages(id) ON DELETE CASCADE,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, branch, repo, arch, package_id),
    FOREIGN KEY (registry_id, branch, repo, arch) REFERENCES apk_repos(registry_id, branch, repo, arch) ON DELETE CASCADE
);
CREATE INDEX idx_apk_repo_packages_package ON apk_repo_packages(package_id);
CREATE INDEX idx_apk_repo_packages_tenant ON apk_repo_packages(tenant_id);

-- A snapshot is one generated APKINDEX of a repository, stored under the
-- registry's prefix named by checksum. A repository serves its active
-- snapshot. A snapshot of a registry with tenant signing is pending until its
-- signature is uploaded, which produces the signed index; a newer snapshot
-- replaces a pending one. Older snapshots stay, up to a few, so that an index a
-- client fetched stays consistent with the registry's records.
CREATE TABLE apk_snapshots (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id      uuid NOT NULL,
    branch           text NOT NULL,
    repo             text NOT NULL,
    arch             text NOT NULL,
    revision         bigint NOT NULL,
    built_generation bigint NOT NULL,
    state            text NOT NULL CHECK (state IN ('pending', 'active', 'retired')),
    -- The unsigned index content segment, which a signature covers.
    content_sha256   text NOT NULL,
    content_key      text NOT NULL,
    content_size     bigint NOT NULL,
    -- The final signed APKINDEX.tar.gz; empty while unsigned.
    signed_sha256    text NOT NULL DEFAULT '',
    signed_key       text NOT NULL DEFAULT '',
    signed_size      bigint NOT NULL DEFAULT 0,
    -- Fingerprint of the registered key whose signature the index carries.
    signed_by        text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    activated_at     timestamptz,
    UNIQUE (registry_id, branch, repo, arch, revision),
    FOREIGN KEY (registry_id, branch, repo, arch) REFERENCES apk_repos(registry_id, branch, repo, arch) ON DELETE CASCADE
);
CREATE INDEX idx_apk_snapshots_tenant ON apk_snapshots(tenant_id);
CREATE UNIQUE INDEX idx_apk_snapshots_active ON apk_snapshots(registry_id, branch, repo, arch) WHERE state = 'active';
CREATE UNIQUE INDEX idx_apk_snapshots_pending ON apk_snapshots(registry_id, branch, repo, arch) WHERE state = 'pending';
