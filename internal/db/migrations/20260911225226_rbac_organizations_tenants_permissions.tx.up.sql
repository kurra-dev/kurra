-- Organization/Tenant CRUD — new admin resources (GET/PUT on an
-- organization's own record, GET/PUT/DELETE on a tenant's). Same "one resource, its own
-- resource:action keys" pattern as roles:read/roles:write in
-- 20260906151123_rbac_roles_permission. Merged before the application
-- code that checks these keys — safe to run alone since nothing
-- references them yet.

INSERT INTO permissions (key, description) VALUES
    ('organizations:read', 'View an organization''s own record (name, slug, max_tenants).'),
    ('organizations:write', 'Rename an organization.'),
    ('tenants:read', 'View a tenant''s own record (name, slug, max_upstreams, organization_id).'),
    ('tenants:write', 'Rename a tenant.');

-- admin: every permission, including these four — the
-- 20260905232415_rbac_permissions_roles grant is a snapshot at that migration's run time, not a live view; it does not
-- pick up catalog rows added afterward, so this needs its own explicit
-- grant (same reasoning as roles:read/roles:write's admin grant).
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('organizations:read'), ('organizations:write'),
    ('tenants:read'), ('tenants:write')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

-- read_only/member/auditor/security_manager: read only. Unlike
-- roles:read (an identity/access-administration concern deliberately
-- kept out of member/read_only/security_manager's reach), an organization/tenant's own name and slug are basic
-- identifying metadata, not privileged configuration — the same
-- posture settings:read/upstreams:read/credentials:read already take
-- for these four roles. Write stays admin-only, same as roles:write.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('organizations:read'), ('tenants:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('read_only', 'member', 'auditor', 'security_manager');
