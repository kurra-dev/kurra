SET statement_timeout = 0;

-- Trust policies are managed in their tenant: workload_identity:read/write
-- become tenant-scoped (admin writes; admin, security_manager and auditor
-- read), and org_workload_identity:read lists every tenant's policies for
-- the owner and auditor organization roles.

UPDATE permissions
SET scope = 'tenant',
    description = 'View the tenant''s CI workload-identity trust policies.'
WHERE key = 'workload_identity:read';

UPDATE permissions
SET scope = 'tenant',
    description = 'Add, change and remove the tenant''s CI workload-identity trust policies.'
WHERE key = 'workload_identity:write';

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('org_workload_identity:read', 'List the CI workload-identity trust policies of every tenant in the organization.', 'read', 'org');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('workload_identity:read'), ('workload_identity:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'workload_identity:read'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name IN ('security_manager', 'auditor');
