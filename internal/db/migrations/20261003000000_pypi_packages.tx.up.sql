SET statement_timeout = 0;

-- A tenant's own published PyPI projects: kurra is the origin for these,
-- not a mirror of pypi.org. `normalized_name` is the PEP 503-normalized
-- project name (lowercase, runs of -_. collapsed to a single -) — the
-- only case-/separator-insensitive key PyPI lookups actually use;
-- `display_name` keeps the name as the upload itself declared it, for a
-- served simple-index document's own "name" field.
-- IF NOT EXISTS because a database that predates this migration already
-- has these tables.
CREATE TABLE IF NOT EXISTS pypi_packages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    normalized_name text NOT NULL,
    display_name    text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, normalized_name)
);
CREATE INDEX IF NOT EXISTS idx_pypi_packages_tenant ON pypi_packages(tenant_id);

-- One row per uploaded file — unlike npm/NuGet/Cargo's one-tarball-per-
-- version, a single PyPI release is typically several independently
-- `twine upload`ed files (an sdist plus one or more wheels). `metadata`
-- is the upload form's own fields (summary/author/classifiers/
-- requires_dist/...) verbatim, minus the file content and the
-- client-declared digests (never trusted — see content_digest below).
CREATE TABLE IF NOT EXISTS pypi_package_files (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES pypi_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    filename       text NOT NULL,
    filetype       text NOT NULL, -- "sdist" or "bdist_wheel"
    metadata       jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL, -- sha256 of the file; also its blob storage key
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, filename)
);
CREATE INDEX IF NOT EXISTS idx_pypi_package_files_package ON pypi_package_files(package_id);
