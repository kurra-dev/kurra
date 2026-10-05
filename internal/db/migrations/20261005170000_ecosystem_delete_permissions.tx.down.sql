SET statement_timeout = 0;

UPDATE permissions
SET description = 'Unpublish versions or whole packages from a hosted npm registry.'
WHERE key = 'npm:delete';

DELETE FROM api_token_permissions WHERE permission_key IN (
    'oci:delete', 'helm:delete', 'pypi:delete', 'maven:delete', 'nuget:delete',
    'go:delete', 'cargo:delete', 'rubygems:delete', 'composer:delete',
    'terraform:delete', 'apt:delete', 'rpm:delete', 'apk:delete'
);
DELETE FROM role_permissions WHERE permission_key IN (
    'oci:delete', 'helm:delete', 'pypi:delete', 'maven:delete', 'nuget:delete',
    'go:delete', 'cargo:delete', 'rubygems:delete', 'composer:delete',
    'terraform:delete', 'apt:delete', 'rpm:delete', 'apk:delete'
);
DELETE FROM permissions WHERE key IN (
    'oci:delete', 'helm:delete', 'pypi:delete', 'maven:delete', 'nuget:delete',
    'go:delete', 'cargo:delete', 'rubygems:delete', 'composer:delete',
    'terraform:delete', 'apt:delete', 'rpm:delete', 'apk:delete'
);
