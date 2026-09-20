SET statement_timeout = 0;

-- Adds pypi:publish, the RBAC gate for a tenant uploading (twine
-- upload) or admin-deleting its own PyPI project releases
-- (enterprise-only — see the architecture doc's "Extending kurra" and
-- the self-hosted publish design). Same "one resource, its own
-- resource:action key" pattern as npm:publish / maven:publish /
-- nuget:publish / cargo:publish. On its own branch, merged before the
-- application code that checks this key (CLAUDE.md's migration-
-- isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('pypi:publish', 'Upload or delete a tenant''s own PyPI project release.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'pypi:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'pypi:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
