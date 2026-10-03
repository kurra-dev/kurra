SET statement_timeout = 0;

-- Hosted Terraform modules and providers belong to a hosted registry, not
-- directly to a tenant. The module tables held only disposable data and are
-- replaced; the provider tables are new.
DROP TABLE IF EXISTS terraform_module_package_versions;
DROP TABLE IF EXISTS terraform_module_packages;

-- One row per module of a registry. namespace, name and system are stored
-- lowercase: addresses are compared case-insensitively.
CREATE TABLE terraform_module_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    namespace   text NOT NULL,
    name        text NOT NULL,
    system      text NOT NULL, -- target provider, e.g. "aws"
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, namespace, name, system)
);
CREATE INDEX idx_terraform_module_packages_tenant ON terraform_module_packages(tenant_id);

-- One row per uploaded version. A version never changes once ready: the row
-- is the claim on the release while the upload is pending, and its archive
-- lives at a key derived from content_digest
-- (<registry-id>/terraform/blobs/sha256/<hex>). version is the spelling of the
-- first upload; version_key is the canonical form (build metadata dropped), the
-- identity, so 1.0.0+a and 1.0.0+b are one release.
CREATE TABLE terraform_module_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id     uuid NOT NULL REFERENCES terraform_module_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    version_key    text NOT NULL,
    content_digest text NOT NULL, -- sha256 of the archive
    size_bytes     bigint NOT NULL,
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    published_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_terraform_module_package_versions_package ON terraform_module_package_versions(package_id);
CREATE INDEX idx_terraform_module_package_versions_registry ON terraform_module_package_versions(registry_id);
CREATE INDEX idx_terraform_module_package_versions_pending ON terraform_module_package_versions(pending_since) WHERE state = 'pending';

-- One row per provider (namespace/type) of a registry.
CREATE TABLE terraform_providers (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    namespace   text NOT NULL,
    type        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, namespace, type)
);
CREATE INDEX idx_terraform_providers_tenant ON terraform_providers(tenant_id);

-- One row per published provider version, claimed like a module version. The
-- SHA256SUMS file and its binary detached signature live at content-addressed
-- keys; signing_key_id is the registered key (registry_signing_keys) the
-- signature verified against at upload.
CREATE TABLE terraform_provider_versions (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id      uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    provider_id      uuid NOT NULL REFERENCES terraform_providers(id) ON DELETE CASCADE,
    version          text NOT NULL,
    version_key      text NOT NULL,
    protocols        text[] NOT NULL DEFAULT '{}',
    shasums_digest   text NOT NULL,
    shasums_size     bigint NOT NULL,
    signature_digest text NOT NULL,
    signing_key_id   uuid NOT NULL,
    published_by     text NOT NULL DEFAULT '',
    state            text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since    timestamptz,
    removed_at       timestamptz,
    removed_by       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    published_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (provider_id, version_key)
);
CREATE INDEX idx_terraform_provider_versions_provider ON terraform_provider_versions(provider_id);
CREATE INDEX idx_terraform_provider_versions_registry ON terraform_provider_versions(registry_id);
CREATE INDEX idx_terraform_provider_versions_pending ON terraform_provider_versions(pending_since) WHERE state = 'pending';

-- One row per platform zip of a provider version.
CREATE TABLE terraform_provider_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    version_id  uuid NOT NULL REFERENCES terraform_provider_versions(id) ON DELETE CASCADE,
    os          text NOT NULL,
    arch        text NOT NULL,
    filename    text NOT NULL,
    sha256      text NOT NULL, -- of the zip; also its blob key
    size_bytes  bigint NOT NULL,
    UNIQUE (version_id, os, arch)
);
CREATE INDEX idx_terraform_provider_packages_version ON terraform_provider_packages(version_id);
