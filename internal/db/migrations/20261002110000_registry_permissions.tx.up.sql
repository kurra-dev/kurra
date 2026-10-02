SET statement_timeout = 0;

-- Adds the registry-management and per-registry access permissions.
-- admin gets all of them; member may pull and push but not manage or
-- delete; read_only and auditor get the read permissions only.
-- security_manager is deliberately not granted any of them. The wildcard
-- grants of the original role migration do not re-fire for permissions
-- added later, so every grant is explicit here.

INSERT INTO permissions (key, description) VALUES
    ('registries:admin', 'Create, configure and remove registries, and override name reservations.'),
    ('registries:hard_delete', 'Permanently purge a removed registry''s content.'),
    ('npm:unpublish', 'Remove a published npm package version.'),
    ('oci:pull', 'Pull images from a Docker/OCI registry.'),
    ('helm:read', 'Read charts from a Helm registry.'),
    ('helm:push', 'Push charts to a Helm registry.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('registries:admin'), ('registries:hard_delete'), ('npm:unpublish'),
    ('oci:pull'), ('helm:read'), ('helm:push')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('oci:pull'), ('helm:read'), ('helm:push')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'member';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('oci:pull'), ('helm:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('read_only', 'auditor');
