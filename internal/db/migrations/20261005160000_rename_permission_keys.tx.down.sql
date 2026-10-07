SET statement_timeout = 0;

-- Restores the old keys and moves every grant back to them. The dropped keys
-- come back with the built-in role grants they had; grants of them to custom
-- roles or tokens were deleted on the way up and are not restored.

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('oci:push', 'Push an OCI image or Helm chart to a mirrored upstream.', 'publish', 'registry'),
    ('helm:push', 'Push charts to a Helm registry.', 'publish', 'registry'),
    ('go_modules:write', 'Upload a tenant''s own Go module to kurra''s admin API.', 'publish', 'registry'),
    ('terraform_modules:write', 'Upload a tenant''s own Terraform module to kurra''s admin API.', 'publish', 'registry'),
    ('composer_packages:write', 'Upload a tenant''s own published Composer package to kurra''s admin API.', 'publish', 'registry'),
    ('rpm_packages:write', 'Upload a tenant''s own published RPM package to kurra''s admin API.', 'publish', 'registry'),
    ('apt_packages:write', 'Upload .deb packages to a hosted apt registry and activate its signed Release files.', 'publish', 'registry'),
    ('apk_packages:write', 'Upload .apk packages to a hosted apk registry and activate its signed APKINDEX.', 'publish', 'registry'),
    ('helm:read', 'Read charts from a Helm registry.', 'pull', 'registry'),
    ('npm:unpublish', 'Remove a published npm package version.', 'delete', 'registry'),
    ('upstreams:read', 'List a tenant''s configured upstreams.', 'read', 'tenant'),
    ('upstreams:write', 'Create or delete a tenant''s configured upstreams.', 'write', 'tenant'),
    ('helm_registries:read', 'List a tenant''s virtual Helm registries and charts.', 'read', 'tenant'),
    ('helm_registries:write', 'Create or delete a tenant''s virtual Helm registry.', 'write', 'tenant'),
    ('helm_registries:charts:write', 'Upload a chart to a tenant''s virtual Helm registry.', 'write', 'tenant');

INSERT INTO role_permissions (role_id, permission_key)
SELECT rp.role_id, m.old_key
FROM role_permissions rp
JOIN (VALUES
    ('oci:push', 'oci:publish'),
    ('helm:push', 'helm:publish'),
    ('go_modules:write', 'go:publish'),
    ('terraform_modules:write', 'terraform:publish'),
    ('composer_packages:write', 'composer:publish'),
    ('rpm_packages:write', 'rpm:publish'),
    ('apt_packages:write', 'apt:publish'),
    ('apk_packages:write', 'apk:publish'),
    ('helm:read', 'helm:pull'),
    ('npm:unpublish', 'npm:delete'),
    ('upstreams:read', 'registries:read')
) AS m(old_key, new_key) ON rp.permission_key = m.new_key
ON CONFLICT DO NOTHING;

INSERT INTO api_token_permissions (token_id, permission_key)
SELECT tp.token_id, m.old_key
FROM api_token_permissions tp
JOIN (VALUES
    ('oci:push', 'oci:publish'),
    ('helm:push', 'helm:publish'),
    ('go_modules:write', 'go:publish'),
    ('terraform_modules:write', 'terraform:publish'),
    ('composer_packages:write', 'composer:publish'),
    ('rpm_packages:write', 'rpm:publish'),
    ('apt_packages:write', 'apt:publish'),
    ('apk_packages:write', 'apk:publish'),
    ('helm:read', 'helm:pull'),
    ('npm:unpublish', 'npm:delete'),
    ('upstreams:read', 'registries:read')
) AS m(old_key, new_key) ON tp.permission_key = m.new_key
ON CONFLICT DO NOTHING;

DELETE FROM role_permissions WHERE permission_key IN (
    'oci:publish', 'helm:publish', 'go:publish', 'terraform:publish',
    'composer:publish', 'rpm:publish', 'apt:publish', 'apk:publish',
    'helm:pull', 'npm:delete', 'registries:read'
);
DELETE FROM api_token_permissions WHERE permission_key IN (
    'oci:publish', 'helm:publish', 'go:publish', 'terraform:publish',
    'composer:publish', 'rpm:publish', 'apt:publish', 'apk:publish',
    'helm:pull', 'npm:delete', 'registries:read'
);
DELETE FROM permissions WHERE key IN (
    'oci:publish', 'helm:publish', 'go:publish', 'terraform:publish',
    'composer:publish', 'rpm:publish', 'apt:publish', 'apk:publish',
    'helm:pull', 'npm:delete', 'registries:read'
);

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('upstreams:write'), ('helm_registries:read'), ('helm_registries:write'),
    ('helm_registries:charts:write')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin'
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'helm_registries:read'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name IN ('member', 'read_only', 'security_manager')
ON CONFLICT DO NOTHING;

UPDATE permissions
SET description = 'Publish, deprecate, or unpublish a tenant''s own npm package.'
WHERE key = 'npm:publish';
