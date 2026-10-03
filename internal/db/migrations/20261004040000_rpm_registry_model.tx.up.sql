SET statement_timeout = 0;

-- Hosted RPM packages belong to a hosted registry, not to a tenant's
-- "published" upstream row. The table held only disposable data and is
-- replaced.
DROP TABLE IF EXISTS rpm_packages;

-- One row per uploaded package file. The row is the claim on the file name
-- while the upload is pending. Uniqueness ignores the epoch: dnf names the
-- file name-version-release.arch.rpm whatever the epoch, so two uploads that
-- differ only in epoch would share one path.
CREATE TABLE rpm_packages (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name           text NOT NULL,
    epoch          integer NOT NULL DEFAULT 0,
    version        text NOT NULL,
    release        text NOT NULL,
    arch           text NOT NULL,
    -- Canonical form of version-release/arch (internal/tombstones.CanonicalVersion).
    version_key    text NOT NULL,
    summary        text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    license        text NOT NULL DEFAULT '',
    vendor         text NOT NULL DEFAULT '',
    packager       text NOT NULL DEFAULT '',
    url            text NOT NULL DEFAULT '',
    source_rpm     text NOT NULL DEFAULT '',
    build_time     timestamptz,
    size_installed bigint NOT NULL DEFAULT 0,
    archive_size   bigint NOT NULL DEFAULT 0,
    -- Byte range of the main header in the file (rpm:header-range).
    header_start   bigint NOT NULL DEFAULT 0,
    header_end     bigint NOT NULL DEFAULT 0,
    -- Each dependency list is a JSON array of {name, flags, epoch, version,
    -- release, pre} read from the uploaded file's header at upload time.
    provides       jsonb NOT NULL DEFAULT '[]',
    requires       jsonb NOT NULL DEFAULT '[]',
    conflicts      jsonb NOT NULL DEFAULT '[]',
    obsoletes      jsonb NOT NULL DEFAULT '[]',
    recommends     jsonb NOT NULL DEFAULT '[]',
    suggests       jsonb NOT NULL DEFAULT '[]',
    supplements    jsonb NOT NULL DEFAULT '[]',
    enhances       jsonb NOT NULL DEFAULT '[]',
    -- files is a JSON array of {path, kind} (kind is "", "dir" or "ghost");
    -- changelog the newest entries as {time, author, text}.
    files          jsonb NOT NULL DEFAULT '[]',
    changelog      jsonb NOT NULL DEFAULT '[]',
    content_digest text NOT NULL, -- sha256 of the .rpm and the key of its blob
    size_bytes     bigint NOT NULL,
    -- Key ids of the signatures that verified against the registry's keys.
    signed_by      text NOT NULL DEFAULT '',
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (registry_id, name, version, release, arch),
    UNIQUE (registry_id, name, version_key)
);
CREATE INDEX idx_rpm_packages_tenant ON rpm_packages(tenant_id);
CREATE INDEX idx_rpm_packages_registry ON rpm_packages(registry_id, state);
CREATE INDEX idx_rpm_packages_pending ON rpm_packages(pending_since) WHERE state = 'pending';

-- The change counter of a registry's package list. Every package that becomes
-- ready bumps it, and a snapshot records the counter it was built at, so a
-- writer can tell whether the published metadata already covers its change.
CREATE TABLE rpm_repo_state (
    registry_id uuid PRIMARY KEY REFERENCES registries(id) ON DELETE CASCADE,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    generation  bigint NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- A snapshot is one generated repomd.xml: the metadata files it names are
-- stored under the registry's prefix, named by their checksum. A registry
-- serves its active snapshot. With tenant signing a new snapshot is pending
-- until the tenant uploads a signature of its repomd.xml that verifies
-- against a registered key, and kurra never signs. A pending snapshot is
-- replaced by the next one; the replaced and the previously active snapshots
-- are retired.
CREATE TABLE rpm_snapshots (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id      uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    revision         bigint NOT NULL,
    built_generation bigint NOT NULL,
    state            text NOT NULL CHECK (state IN ('pending', 'active', 'retired')),
    repomd           bytea NOT NULL,
    repomd_sha256    text NOT NULL,
    signature        bytea,
    signed_by        text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    activated_at     timestamptz,
    UNIQUE (registry_id, revision),
    UNIQUE (registry_id, built_generation)
);
CREATE INDEX idx_rpm_snapshots_tenant ON rpm_snapshots(tenant_id);
CREATE UNIQUE INDEX idx_rpm_snapshots_active ON rpm_snapshots(registry_id) WHERE state = 'active';
CREATE UNIQUE INDEX idx_rpm_snapshots_pending ON rpm_snapshots(registry_id) WHERE state = 'pending';
