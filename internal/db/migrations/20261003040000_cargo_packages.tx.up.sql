SET statement_timeout = 0;

-- A tenant's own published Cargo crates: kurra is the origin for these,
-- not a mirror of index.crates.io. Same Package/Version split as
-- npm_packages/npm_package_versions — a Cargo crate (like npm's) is one
-- immutable tarball per version, with one extra per-version mutable flag
-- (`yanked`).
-- IF NOT EXISTS because a database that predates this migration already
-- has these tables.
CREATE TABLE IF NOT EXISTS cargo_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE INDEX IF NOT EXISTS idx_cargo_packages_tenant ON cargo_packages(tenant_id);

-- One row per published version. `metadata` is the publish payload's
-- own metadata JSON (deps/features/links/rust_version/...), kept
-- verbatim so the sparse-index line can be regenerated from it on every
-- read — see internal/cargohosted's cargoIndexLine. `yanked` is the
-- one field the index format lets change after publish (cargo
-- yank/unyank flip it in place); everything else is immutable once
-- published, same as npm.
CREATE TABLE IF NOT EXISTS cargo_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES cargo_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    metadata       jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL, -- sha256 of the .crate; also the index line's "cksum" and the blob storage key
    size_bytes     bigint NOT NULL,
    yanked         boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX IF NOT EXISTS idx_cargo_package_versions_package ON cargo_package_versions(package_id);
