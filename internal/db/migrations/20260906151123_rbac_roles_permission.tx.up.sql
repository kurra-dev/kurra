-- RBAC redesign, Phase 4 — see the RBAC model review's
-- "Task: Phase 4 — custom-role CRUD". Adds the two permissions the
-- Phase 4 admin API (POST/GET/PUT/DELETE /tenants/:tenant_id/roles) gates
-- on. This is a new admin resource Phase 1's audit couldn't have found
-- (the CRUD surface didn't exist yet) — same "one resource, its own
-- resource:action keys" pattern governance/sso_connections/etc. already
-- followed for theirs. On its own branch, merged before the application
-- code that checks these keys (see CLAUDE.md's migration-isolation rule)
-- — safe to run alone since nothing references them yet.

INSERT INTO permissions (key, description) VALUES
    ('roles:read', 'List a tenant''s roles (system and custom) and their permission bundles.'),
    ('roles:write', 'Create, edit, or delete a tenant''s custom roles.');

-- admin: every permission, including these two. The Phase 1 migration's
-- admin grant is a snapshot at that migration's run time (a cross join
-- over whatever rows existed in `permissions` then), not a live view —
-- it does not pick up catalog rows added afterward, so this needs its
-- own explicit grant.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('roles:read'), ('roles:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

-- auditor: roles:read only — a role's *definition* is compliance-relevant
-- (decision 14's reasoning for governance:read applies the same way
-- here), editing it is not. member/read_only/security_manager get
-- neither: role management stays outside member's "no user/token/role
-- management" boundary (see 1.4's built-in-roles table), and
-- security_manager's remit is governance/SBOM policy, not identity/access
-- administration.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('roles:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'auditor';
