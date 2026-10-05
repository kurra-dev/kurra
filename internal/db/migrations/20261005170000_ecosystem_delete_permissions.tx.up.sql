SET statement_timeout = 0;

-- Adds a delete permission for every ecosystem that lacked one. <eco>:delete
-- is the only permission that removes content from a registry of that
-- ecosystem (protocol delete, yank/unyank, unlist/relist, admin-API removal);
-- <eco>:publish no longer implies it. Only the built-in admin role holds them.

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('oci:delete', 'Delete manifests, tags and blobs from a hosted Docker/OCI registry.', 'delete', 'registry'),
    ('helm:delete', 'Delete charts and chart versions from a hosted Helm registry.', 'delete', 'registry'),
    ('pypi:delete', 'Yank, unyank and remove projects, releases and files from a hosted PyPI registry.', 'delete', 'registry'),
    ('maven:delete', 'Remove artifacts and versions from a hosted Maven registry.', 'delete', 'registry'),
    ('nuget:delete', 'Unlist, relist and remove packages from a hosted NuGet registry.', 'delete', 'registry'),
    ('go:delete', 'Remove module versions from a hosted Go registry.', 'delete', 'registry'),
    ('cargo:delete', 'Yank, unyank and remove crates from a hosted Cargo registry.', 'delete', 'registry'),
    ('rubygems:delete', 'Yank and remove gems from a hosted RubyGems registry.', 'delete', 'registry'),
    ('composer:delete', 'Remove packages and versions from a hosted Composer registry.', 'delete', 'registry'),
    ('terraform:delete', 'Remove module and provider versions from a hosted Terraform registry.', 'delete', 'registry'),
    ('apt:delete', 'Remove packages from a hosted apt registry.', 'delete', 'registry'),
    ('rpm:delete', 'Remove packages from a hosted RPM registry.', 'delete', 'registry'),
    ('apk:delete', 'Remove packages from a hosted apk registry.', 'delete', 'registry');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('oci:delete'), ('helm:delete'), ('pypi:delete'), ('maven:delete'),
    ('nuget:delete'), ('go:delete'), ('cargo:delete'), ('rubygems:delete'),
    ('composer:delete'), ('terraform:delete'), ('apt:delete'), ('rpm:delete'),
    ('apk:delete')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

UPDATE permissions
SET description = 'Unpublish versions or whole packages from a hosted npm registry and remove them through the admin API.'
WHERE key = 'npm:delete';
