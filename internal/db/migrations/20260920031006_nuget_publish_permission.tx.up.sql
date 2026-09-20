SET statement_timeout = 0;

-- Adds nuget:publish, the RBAC gate for a tenant pushing/unlisting its
-- own NuGet packages (enterprise-only — see the architecture doc's
-- "Extending kurra" and the self-hosted publish design). Same
-- "one resource, its own resource:action key" pattern as npm:publish /
-- maven:publish. On its own branch, merged before the application code
-- that checks this key (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('nuget:publish', 'Push or delete a tenant''s own NuGet package.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'nuget:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'nuget:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
