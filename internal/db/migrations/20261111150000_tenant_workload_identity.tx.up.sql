SET statement_timeout = 0;

-- Trust policies are managed in their tenant: workload_identity:read/write
-- become tenant-scoped (admin writes; admin, security_manager and auditor
-- read).

UPDATE permissions
SET scope = 'tenant',
    description = 'View the tenant''s CI workload-identity trust policies.'
WHERE key = 'workload_identity:read';

UPDATE permissions
SET scope = 'tenant',
    description = 'Add, change and remove the tenant''s CI workload-identity trust policies.'
WHERE key = 'workload_identity:write';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('workload_identity:read'), ('workload_identity:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'workload_identity:read'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name IN ('security_manager', 'auditor');
