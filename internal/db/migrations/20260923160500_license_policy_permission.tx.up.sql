SET statement_timeout = 0;

-- Adds license_policy:read/write, the RBAC gate for a tenant's SPDX
-- license allow/deny policy (enterprise-only — see
-- enterprise/licensecompliance, the SPDX license compliance design).
-- Deliberately restrictive, mirroring governance:read/write's posture
-- (20260905232415_rbac_permissions_roles' decision 14) and audit:read's
-- later precedent (20260923150000_audit_read_permission) rather than
-- provenance:read's broad one: a tenant's license policy is exactly the
-- kind of compliance-sensitive configuration decision 14 carves out for
-- the auditor persona (read only) and security_manager/admin (read and
-- write), not something read_only/member should gain just because the
-- key happens to end in `:read`. Neither role_permissions wildcard grant
-- (read_only/member's `%:read` match, admin's blanket "every
-- permission") re-fires for a permission added after that original bulk
-- migration, so every relevant role is granted explicitly here, same
-- convention as governance:read/audit:read's own later siblings. On its
-- own branch, merged before the application code that checks these keys
-- (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('license_policy:read', 'View a tenant''s SPDX license allow/deny policy.'),
    ('license_policy:write', 'Set or clear a tenant''s SPDX license allow/deny policy.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('license_policy:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager', 'auditor');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('license_policy:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager');
