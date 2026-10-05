SET statement_timeout = 0;

-- Classifies every permission by the kind of action it grants (verb_class)
-- and what it acts on (scope), matching the catalog in internal/rbac. There
-- is no default: a permission added later states both, and any row this
-- migration does not classify fails the NOT NULL below.
--
-- billing:read and billing:write are seeded only by the saas migration set,
-- which may have run before this migration or may run after it. Rows already
-- present are classified here; the saas migration classifies its own rows
-- when it inserts them after this one.

ALTER TABLE permissions
    ADD COLUMN verb_class text,
    ADD COLUMN scope text;

UPDATE permissions p
SET verb_class = v.verb_class, scope = v.scope
FROM (VALUES
    ('users:read', 'read', 'tenant'),
    ('users:write', 'write', 'tenant'),
    ('sessions:revoke', 'action', 'tenant'),
    ('tokens:read', 'read', 'tenant'),
    ('tokens:write', 'write', 'tenant'),
    ('usage:read', 'read', 'tenant'),
    ('settings:read', 'read', 'tenant'),
    ('settings:write', 'write', 'tenant'),
    ('upstreams:read', 'read', 'tenant'),
    ('upstreams:write', 'write', 'tenant'),
    ('credentials:read', 'read', 'tenant'),
    ('credentials:write', 'write', 'tenant'),
    ('artifacts:read', 'read', 'tenant'),
    ('oci_images:read', 'read', 'tenant'),
    ('bucket:read', 'read', 'tenant'),
    ('bucket:write', 'write', 'tenant'),
    ('org_tenants:read', 'read', 'org'),
    ('org_tenants:write', 'write', 'org'),
    ('org_settings:read', 'read', 'org'),
    ('org_settings:write', 'write', 'org'),
    ('entitlements:read', 'read', 'org'),
    ('oci:push', 'publish', 'registry'),
    ('npm:publish', 'publish', 'registry'),
    ('maven:publish', 'publish', 'registry'),
    ('nuget:publish', 'publish', 'registry'),
    ('cargo:publish', 'publish', 'registry'),
    ('pypi:publish', 'publish', 'registry'),
    ('rubygems:publish', 'publish', 'registry'),
    ('governance:read', 'read', 'tenant'),
    ('governance:write', 'write', 'tenant'),
    ('sbom:read', 'read', 'tenant'),
    ('sbom:retry', 'action', 'tenant'),
    ('helm_registries:read', 'read', 'tenant'),
    ('helm_registries:write', 'write', 'tenant'),
    ('helm_registries:charts:write', 'write', 'tenant'),
    ('go_modules:write', 'publish', 'registry'),
    ('terraform_modules:write', 'publish', 'registry'),
    ('composer_packages:write', 'publish', 'registry'),
    ('rpm_packages:write', 'publish', 'registry'),
    ('apt_packages:write', 'publish', 'registry'),
    ('apk_packages:write', 'publish', 'registry'),
    ('provenance:read', 'read', 'tenant'),
    ('provenance:write', 'write', 'tenant'),
    ('audit:read', 'read', 'tenant'),
    ('org_memberships:write', 'write', 'org'),
    ('sso_connections:write', 'write', 'org'),
    ('upstream_access:write', 'write', 'tenant'),
    ('license_policy:read', 'read', 'tenant'),
    ('license_policy:write', 'write', 'tenant'),
    ('network_allowlist:read', 'read', 'org'),
    ('network_allowlist:write', 'write', 'org'),
    ('workload_identity:read', 'read', 'org'),
    ('workload_identity:write', 'write', 'org'),
    ('roles:read', 'read', 'tenant'),
    ('roles:write', 'write', 'tenant'),
    ('organizations:read', 'read', 'org'),
    ('organizations:write', 'write', 'org'),
    ('tenants:read', 'read', 'tenant'),
    ('tenants:write', 'write', 'tenant'),
    ('registries:admin', 'admin', 'tenant'),
    ('registries:hard_delete', 'admin', 'tenant'),
    ('npm:unpublish', 'delete', 'registry'),
    ('oci:pull', 'pull', 'registry'),
    ('helm:read', 'pull', 'registry'),
    ('helm:push', 'publish', 'registry'),
    ('npm:pull', 'pull', 'registry'),
    ('pypi:pull', 'pull', 'registry'),
    ('maven:pull', 'pull', 'registry'),
    ('nuget:pull', 'pull', 'registry'),
    ('go:pull', 'pull', 'registry'),
    ('cargo:pull', 'pull', 'registry'),
    ('rubygems:pull', 'pull', 'registry'),
    ('composer:pull', 'pull', 'registry'),
    ('terraform:pull', 'pull', 'registry'),
    ('apt:pull', 'pull', 'registry'),
    ('rpm:pull', 'pull', 'registry'),
    ('apk:pull', 'pull', 'registry'),
    ('billing:read', 'read', 'org'),
    ('billing:write', 'write', 'org')
) AS v(key, verb_class, scope)
WHERE p.key = v.key;

ALTER TABLE permissions
    ALTER COLUMN verb_class SET NOT NULL,
    ALTER COLUMN scope SET NOT NULL,
    ADD CONSTRAINT permissions_verb_class_check
        CHECK (verb_class IN ('pull', 'publish', 'delete', 'read', 'write', 'action', 'admin')),
    ADD CONSTRAINT permissions_scope_check
        CHECK (scope IN ('registry', 'tenant', 'org'));
