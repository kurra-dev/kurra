-- Adds the read half of org_tenants — org_tenants:write (already seeded)
-- only ever gated tenant *creation*; the upcoming org-scoped tenant
-- management UI also needs to *list* an organization's tenants, which
-- has no permission of its own yet. Same "one resource, its own
-- resource:action keys" pattern as organizations:read/tenants:read in
-- 20260911225226_rbac_organizations_tenants_permissions. On its own
-- branch, merged before the application code that checks this key (see
-- CLAUDE.md's migration-isolation rule) — safe to run alone since
-- nothing references it yet.

INSERT INTO permissions (key, description) VALUES
    ('org_tenants:read', 'List the tenants within an organization.');

-- admin: every permission, including this one — the
-- 20260905232415_rbac_permissions_roles grant is a snapshot at that migration's run time, not a live view; it does not
-- pick up catalog rows added afterward, so this needs its own explicit
-- grant (same reasoning as organizations:read/tenants:read's admin grant).
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'org_tenants:read'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

-- read_only/member/auditor/security_manager: read only, same posture as
-- organizations:read/tenants:read — a tenant's name and slug are basic
-- identifying metadata, not privileged configuration. Write (creating or
-- deleting a tenant) stays admin-only via org_tenants:write.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'org_tenants:read'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name IN ('read_only', 'member', 'auditor', 'security_manager');
