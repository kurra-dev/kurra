SET statement_timeout = 0;

-- Adds cargo:publish, the RBAC gate for a tenant publishing/yanking its
-- own Cargo crates (enterprise-only — see the architecture doc's
-- "Extending kurra" and the self-hosted publish design). Same
-- "one resource, its own resource:action key" pattern as npm:publish /
-- maven:publish / nuget:publish. On its own branch, merged before the
-- application code that checks this key (CLAUDE.md's migration-
-- isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('cargo:publish', 'Publish, yank, or unyank a tenant''s own Cargo crate.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'cargo:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'cargo:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
