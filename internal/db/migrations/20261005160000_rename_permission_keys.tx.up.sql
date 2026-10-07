SET statement_timeout = 0;

-- Renames permission keys to the <ecosystem>:<verb> shape and drops keys no
-- route checks. A renamed key keeps its meaning and its holders: every role
-- and token grant of the old key moves to the new one.

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('oci:publish', 'Push images and other OCI artifacts to a hosted Docker/OCI registry.', 'publish', 'registry'),
    ('helm:publish', 'Upload charts to a hosted Helm registry.', 'publish', 'registry'),
    ('go:publish', 'Upload Go modules to a hosted Go registry.', 'publish', 'registry'),
    ('terraform:publish', 'Upload modules and providers to a hosted Terraform registry.', 'publish', 'registry'),
    ('composer:publish', 'Upload packages to a hosted Composer registry and mark them abandoned.', 'publish', 'registry'),
    ('rpm:publish', 'Upload RPM packages to a hosted RPM registry and activate its signed repomd.xml.', 'publish', 'registry'),
    ('apt:publish', 'Upload .deb packages to a hosted apt registry and activate its signed Release files.', 'publish', 'registry'),
    ('apk:publish', 'Upload .apk packages to a hosted apk registry and activate its signed APKINDEX.', 'publish', 'registry'),
    ('helm:pull', 'Pull charts from a Helm registry.', 'pull', 'registry'),
    ('npm:delete', 'Unpublish versions or whole packages from a hosted npm registry.', 'delete', 'registry'),
    ('registries:read', 'List a tenant''s registries and view their configuration and tombstones.', 'read', 'tenant');

INSERT INTO role_permissions (role_id, permission_key)
SELECT rp.role_id, m.new_key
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
) AS m(old_key, new_key) ON rp.permission_key = m.old_key
ON CONFLICT DO NOTHING;

INSERT INTO api_token_permissions (token_id, permission_key)
SELECT tp.token_id, m.new_key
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
) AS m(old_key, new_key) ON tp.permission_key = m.old_key
ON CONFLICT DO NOTHING;

DELETE FROM role_permissions WHERE permission_key IN (
    'oci:push', 'helm:push', 'go_modules:write', 'terraform_modules:write',
    'composer_packages:write', 'rpm_packages:write', 'apt_packages:write',
    'apk_packages:write', 'helm:read', 'npm:unpublish', 'upstreams:read',
    'upstreams:write', 'helm_registries:read', 'helm_registries:write',
    'helm_registries:charts:write'
);
DELETE FROM api_token_permissions WHERE permission_key IN (
    'oci:push', 'helm:push', 'go_modules:write', 'terraform_modules:write',
    'composer_packages:write', 'rpm_packages:write', 'apt_packages:write',
    'apk_packages:write', 'helm:read', 'npm:unpublish', 'upstreams:read',
    'upstreams:write', 'helm_registries:read', 'helm_registries:write',
    'helm_registries:charts:write'
);
DELETE FROM permissions WHERE key IN (
    'oci:push', 'helm:push', 'go_modules:write', 'terraform_modules:write',
    'composer_packages:write', 'rpm_packages:write', 'apt_packages:write',
    'apk_packages:write', 'helm:read', 'npm:unpublish', 'upstreams:read',
    'upstreams:write', 'helm_registries:read', 'helm_registries:write',
    'helm_registries:charts:write'
);

UPDATE permissions
SET description = 'Publish, deprecate and dist-tag versions of a tenant''s own npm packages.'
WHERE key = 'npm:publish';
