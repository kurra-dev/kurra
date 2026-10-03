SET statement_timeout = 0;

-- A tenant's own pushed NuGet packages: kurra is the origin for these, not
-- a mirror of api.nuget.org. One immutable .nupkg per version. package_id
-- is stored lowercase, NuGet's flat-container convention and the only case
-- the mirror route ever looks packages up by.
CREATE TABLE IF NOT EXISTS nuget_packages (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    package_id   text NOT NULL, -- lowercase NuGet package id
    unlisted     boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, package_id)
);
CREATE INDEX IF NOT EXISTS idx_nuget_packages_tenant ON nuget_packages(tenant_id);

-- One row per pushed version. Immutable once created except `unlisted`,
-- which delete does not use: kurra removes a version outright rather than
-- unlisting it.
CREATE TABLE IF NOT EXISTS nuget_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES nuget_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- The package's .nuspec parsed into its id/version/metadata fields, so
    -- a re-served .nuspec doesn't reopen the stored .nupkg zip on every read.
    nuspec         jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL, -- sha512 of the .nupkg (NuGet's own hash algorithm)
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX IF NOT EXISTS idx_nuget_package_versions_package ON nuget_package_versions(package_id);
