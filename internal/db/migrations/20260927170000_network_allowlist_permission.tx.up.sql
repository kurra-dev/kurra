SET statement_timeout = 0;

-- Adds network_allowlist:read/write, the RBAC gate for an organization's
-- private-network SSRF-bypass allowlist (enterprise-only — see
-- enterprise/netallowlist, the private network allowlist design).
-- Deliberately restrictive, mirroring license_policy:read/write's
-- posture (20260923160500_license_policy_permission) and
-- governance:read/write's original precedent
-- (20260905232415_rbac_permissions_roles' decision 14): this gates a
-- security-relevant capability (excepting specific addresses from the
-- default SSRF block), exactly the kind of thing decision 14 reserves
-- for the auditor persona (read only) and security_manager/admin (read
-- and write), not something read_only/member should gain just because
-- the key happens to end in `:read`. Neither role_permissions wildcard
-- grant (read_only/member's `%:read` match, admin's blanket "every
-- permission") re-fires for a permission added after that original bulk
-- migration, so every relevant role is granted explicitly here, same
-- convention as governance:read/audit:read/license_policy:*'s own later
-- siblings. On its own branch, merged before the application code that
-- checks these keys (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('network_allowlist:read', 'View an organization''s private-network SSRF-bypass allowlist.'),
    ('network_allowlist:write', 'Add or remove an organization''s private-network SSRF-bypass allowlist entries.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('network_allowlist:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager', 'auditor');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('network_allowlist:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager');
