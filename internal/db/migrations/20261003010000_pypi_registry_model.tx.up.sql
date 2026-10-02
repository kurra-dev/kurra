SET statement_timeout = 0;

-- Hosted PyPI projects belong to a hosted registry, not directly to a tenant.
-- The earlier tables held only disposable data and are replaced.
DROP TABLE IF EXISTS pypi_package_files;
DROP TABLE IF EXISTS pypi_packages;

-- One row per project of a registry. normalized_name is the PEP 503 form
-- (lowercase, runs of -_. collapsed to a single -), the only key lookups use;
-- display_name keeps the spelling of the first upload.
CREATE TABLE pypi_packages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id     uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    normalized_name text NOT NULL,
    display_name    text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, normalized_name)
);
CREATE INDEX idx_pypi_packages_tenant_name ON pypi_packages(tenant_id, normalized_name);

-- One row per version of a project, keyed by its PEP 440 canonical form so
-- "1.0", "1.0.0" and "v1.0" are one release. Uploads and removals lock the
-- row, so a removal cannot miss an upload that is in flight.
CREATE TABLE pypi_releases (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id       uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id        uuid NOT NULL REFERENCES pypi_packages(id) ON DELETE CASCADE,
    version           text NOT NULL, -- the spelling of the first upload
    canonical_version text NOT NULL,
    state             text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'removed', 'purged')),
    removed_at        timestamptz,
    removed_by        text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, canonical_version)
);
CREATE INDEX idx_pypi_releases_registry ON pypi_releases(registry_id);

-- One row per uploaded file: a release is typically an sdist plus one or
-- more wheels, uploaded independently. The row is the claim on the filename
-- while the upload is pending; its content lives at a key derived from sha256
-- (<registry-id>/pypi/blobs/sha256/<hex>), so a retry, purge or cleanup never
-- acts on a key that could hold different bytes.
CREATE TABLE pypi_package_files (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id       uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id        uuid NOT NULL REFERENCES pypi_packages(id) ON DELETE CASCADE,
    release_id        uuid NOT NULL REFERENCES pypi_releases(id) ON DELETE CASCADE,
    version           text NOT NULL,
    filename          text NOT NULL,
    filetype          text NOT NULL CHECK (filetype IN ('sdist', 'bdist_wheel')),
    pyversion         text NOT NULL DEFAULT '',
    -- The upload form's own fields (summary, author, classifiers,
    -- requires_dist, ...), minus the file and the client-declared digests.
    metadata          jsonb NOT NULL DEFAULT '{}',
    -- Digests of the stored bytes, never taken from the client.
    sha256            text NOT NULL,
    md5               text NOT NULL,
    blake2b_256       text NOT NULL,
    size_bytes        bigint NOT NULL,
    requires_python   text NOT NULL DEFAULT '',
    upload_time       timestamptz NOT NULL DEFAULT now(),
    -- PEP 592 yank: a flag only; a yanked file stays listed and downloadable.
    yanked            boolean NOT NULL DEFAULT false,
    yanked_reason     text NOT NULL DEFAULT '',
    -- The wheel's METADATA was stored at the key of metadata_sha256.
    has_metadata      boolean NOT NULL DEFAULT false,
    metadata_sha256   text NOT NULL DEFAULT '',
    uploaded_by       text NOT NULL DEFAULT '',
    state             text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since     timestamptz,
    removed_at        timestamptz,
    removed_by        text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, filename)
);
CREATE INDEX idx_pypi_package_files_release ON pypi_package_files(release_id);
CREATE INDEX idx_pypi_package_files_registry ON pypi_package_files(registry_id);
-- A release has one source distribution while it is live.
CREATE UNIQUE INDEX uq_pypi_package_files_sdist ON pypi_package_files(release_id)
    WHERE filetype = 'sdist' AND state IN ('pending', 'ready');
