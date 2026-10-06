-- Custom-role CRUD: adds the two permissions the custom-role admin API
-- (POST/GET/PUT/DELETE /tenants/:tenant_id/roles) gates on — same "one
-- resource, its own resource:action keys" pattern governance/
-- sso_connections/etc. already followed for theirs. Merged before the
-- application code that checks these keys — safe to run alone since
-- nothing references them yet.

INSERT INTO permissions (key, description) VALUES
    ('roles:read', 'List a tenant''s roles (system and custom) and their permission bundles.'),
    ('roles:write', 'Create, edit, or delete a tenant''s custom roles.');

-- admin: every permission, including these two.
-- 20260905232415_rbac_permissions_roles' admin grant is a snapshot at that migration's run time (a cross join
-- over whatever rows existed in `permissions` then), not a live view —
-- it does not pick up catalog rows added afterward, so this needs its
-- own explicit grant.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('roles:read'), ('roles:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

-- auditor: roles:read only — a role's *definition* is compliance-relevant
-- (the same reasoning as governance:read), editing it is not.
-- member/read_only/security_manager get neither: role management stays
-- outside member's "no user/token/role management" boundary, and
-- security_manager's remit is governance/SBOM policy, not identity/access
-- administration.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('roles:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'auditor';
