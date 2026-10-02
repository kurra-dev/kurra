SET statement_timeout = 0;

-- A tenant's own published gems (internal/rubygemspackage). Fixed
-- upstream (rubygems.org), so unlike composer/rpm there's no upstream_id:
-- published gems are scoped by tenant alone and shadow/merge into the one
-- public mirror. IF NOT EXISTS keeps databases that already have the tables
-- working.
CREATE TABLE IF NOT EXISTS rubygems_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);

CREATE TABLE IF NOT EXISTS rubygems_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES rubygems_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- platform is "ruby" for a pure-ruby gem, else e.g. "x86_64-linux".
    platform       text NOT NULL DEFAULT 'ruby',
    -- dependencies: JSON array of {name, requirements} (runtime deps
    -- only), extracted from the uploaded gem's own metadata at push time.
    dependencies   jsonb NOT NULL DEFAULT '[]',
    ruby_version   text NOT NULL DEFAULT '',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    yanked         boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version, platform)
);
