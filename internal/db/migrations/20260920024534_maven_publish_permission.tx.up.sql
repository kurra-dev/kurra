SET statement_timeout = 0;

-- Adds maven:publish, the RBAC gate for a tenant publishing/deploying its
-- own Maven artifacts (enterprise-only — see the architecture doc's
-- "Extending kurra" and the self-hosted publish design). Same
-- "one resource, its own resource:action key" pattern as npm:publish in
-- 20260905232415_rbac_permissions_roles. On its own branch, merged before
-- the application code that checks this key (CLAUDE.md's
-- migration-isolation rule) — safe to run alone since nothing references
-- it yet.

INSERT INTO permissions (key, description) VALUES
    ('maven:publish', 'Deploy (mvn deploy) or delete a tenant''s own Maven artifact.');

-- admin: every permission, including this one — the
-- 20260905232415_rbac_permissions_roles grant was a
-- snapshot at that migration's run time, not a live view (see
-- org_tenants:read's identical note).
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'maven:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

-- member: npm:publish's own posture — ecosystem publish sits alongside
-- ordinary operational writes, not user/token/settings/role management.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'maven:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
