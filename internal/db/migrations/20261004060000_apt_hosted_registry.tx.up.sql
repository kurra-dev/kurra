SET statement_timeout = 0;

-- Hosted apt registries: the .deb packages uploaded to a hosted registry, the
-- suites they are listed in, and the Release snapshots generated for each
-- suite. kurra generates the indexes and the Release file but never signs:
-- with tenant signing a snapshot is served only once the tenant uploads a
-- signature of its Release file that verifies against a key registered on the
-- registry.

-- One row per .deb. The pool file name does not carry the epoch, so two
-- uploads that differ only in epoch would share one path and are refused.
CREATE TABLE apt_packages (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id  uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name         text NOT NULL,
    -- Version as written in the control file, epoch included, and without it.
    version      text NOT NULL,
    file_version text NOT NULL,
    arch         text NOT NULL,
    -- Canonical form of epoch:version-revision/architecture
    -- (internal/tombstones.CanonicalVersion).
    version_key  text NOT NULL,
    source       text NOT NULL DEFAULT '',
    -- The control paragraph from the .deb, without Filename, Size or checksums.
    control      text NOT NULL,
    sha256       text NOT NULL,
    sha512       text NOT NULL,
    md5          text NOT NULL,
    size_bytes   bigint NOT NULL,
    published_by text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name, file_version, arch),
    UNIQUE (registry_id, name, version_key)
);
CREATE INDEX idx_apt_packages_tenant ON apt_packages(tenant_id);
CREATE INDEX idx_apt_packages_registry ON apt_packages(registry_id, name);

-- A suite exists once something was listed in it. generation counts the
-- changes to what the suite lists, and a snapshot records the generation it
-- was built at. The row is also the lock that orders changes and snapshots of
-- one suite.
CREATE TABLE apt_suites (
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    suite       text NOT NULL,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    generation  bigint NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, suite)
);
CREATE INDEX idx_apt_suites_tenant ON apt_suites(tenant_id);

-- A package listed in a suite, under one component. A newer version of the
-- same package and architecture in the suite supersedes the listing: the row
-- stays, superseded_at is set, the index stops listing it, and the package
-- file stays stored.
CREATE TABLE apt_suite_packages (
    registry_id   uuid NOT NULL,
    suite         text NOT NULL,
    package_id    uuid NOT NULL REFERENCES apt_packages(id) ON DELETE CASCADE,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    component     text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz,
    PRIMARY KEY (registry_id, suite, package_id),
    FOREIGN KEY (registry_id, suite) REFERENCES apt_suites(registry_id, suite) ON DELETE CASCADE
);
CREATE INDEX idx_apt_suite_packages_package ON apt_suite_packages(package_id);
CREATE INDEX idx_apt_suite_packages_tenant ON apt_suite_packages(tenant_id);

-- A snapshot is one generated Release file of a suite with the index files it
-- lists, which are stored under the registry's prefix named by checksum. A
-- suite serves its active snapshot. A snapshot of a registry with tenant
-- signing is pending until its signature is uploaded; a newer snapshot
-- replaces a pending one. Retired snapshots stay so that the index files they
-- list can still be fetched by hash.
CREATE TABLE apt_snapshots (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id      uuid NOT NULL,
    suite            text NOT NULL,
    revision         bigint NOT NULL,
    built_generation bigint NOT NULL,
    state            text NOT NULL CHECK (state IN ('pending', 'active', 'retired')),
    release          bytea NOT NULL,
    release_sha256   text NOT NULL,
    release_date     timestamptz NOT NULL,
    valid_until      timestamptz,
    -- JSON array of {path, sha256, sha512, size} of the index files the
    -- Release file lists, paths relative to dists/<suite>/.
    files            jsonb NOT NULL DEFAULT '[]',
    -- The tenant's armored detached signature of release and its cleartext
    -- signed copy, as uploaded; either may be empty, never both once active
    -- under tenant signing.
    release_gpg      bytea,
    in_release       bytea,
    signed_by        text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    activated_at     timestamptz,
    UNIQUE (registry_id, suite, revision),
    FOREIGN KEY (registry_id, suite) REFERENCES apt_suites(registry_id, suite) ON DELETE CASCADE
);
CREATE INDEX idx_apt_snapshots_tenant ON apt_snapshots(tenant_id);
CREATE UNIQUE INDEX idx_apt_snapshots_active ON apt_snapshots(registry_id, suite) WHERE state = 'active';
CREATE UNIQUE INDEX idx_apt_snapshots_pending ON apt_snapshots(registry_id, suite) WHERE state = 'pending';
