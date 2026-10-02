SET statement_timeout = 0;

-- A tenant's own published npm packages: kurra is the origin for these,
-- not a mirror of registry.npmjs.org. One row per (tenant, package name).
-- IF NOT EXISTS because a database that predates this migration already
-- has these tables.
CREATE TABLE IF NOT EXISTS npm_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    -- {"latest": "1.2.0", "next": "2.0.0-beta.1", ...}: npm's dist-tag
    -- convention, set from a publish payload or the dist-tag endpoints.
    dist_tags  jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE INDEX IF NOT EXISTS idx_npm_packages_tenant ON npm_packages(tenant_id);

-- One row per published version. Immutable once created except for
-- `deprecated`: a published tarball is never overwritten, only unpublished.
CREATE TABLE IF NOT EXISTS npm_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES npm_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- The version's manifest as the publish payload sent it, minus "dist",
    -- which is always derived from the stored tarball bytes below.
    manifest       jsonb NOT NULL,
    content_digest text NOT NULL, -- sha256 of the tarball; also its blob storage key
    shasum         text NOT NULL, -- sha1 hex, npm's legacy dist.shasum
    integrity      text NOT NULL, -- sha512 SRI ("sha512-...")
    size_bytes     bigint NOT NULL,
    deprecated     text NOT NULL DEFAULT '', -- deprecation message; '' = not deprecated
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX IF NOT EXISTS idx_npm_package_versions_package ON npm_package_versions(package_id);
