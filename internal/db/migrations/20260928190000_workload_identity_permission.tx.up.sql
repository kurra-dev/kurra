SET statement_timeout = 0;

-- Adds workload_identity:read/write, the RBAC gate for an organization's
-- CI workload-identity trust policies (enterprise-only — see
-- enterprise/workloadidentity, the workload identity design).
-- Deliberately restrictive, mirroring network_allowlist:read/write's
-- posture (20260927170000_network_allowlist_permission) and license_policy/
-- governance's original precedent (20260905232415_rbac_permissions_roles'
-- decision 14): a trust policy is functionally "who can self-serve a role
-- grant," the same weight as granting a token directly — not something
-- read_only/member should see configured, let alone change. Neither
-- role_permissions wildcard grant (read_only/member's `%:read` match,
-- admin's blanket "every permission") re-fires for a permission added
-- after that original bulk migration, so every relevant role is granted
-- explicitly here, same convention as governance/audit/license_policy/
-- network_allowlist's own later siblings. On its own branch, merged
-- before the application code that checks these keys (CLAUDE.md's
-- migration-isolation rule).
--
-- This does NOT gate the exchange endpoint itself (POST
-- .../workload-identity/exchange) — that's unauthenticated by necessity
-- (the caller has no kurra credential yet) and gated instead by
-- entitlement.FeatureWorkloadIdentity plus whether a trust policy
-- actually matches the presented claims.

INSERT INTO permissions (key, description) VALUES
    ('workload_identity:read', 'View an organization''s CI workload-identity trust policies.'),
    ('workload_identity:write', 'Create or remove an organization''s CI workload-identity trust policies.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('workload_identity:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager', 'auditor');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('workload_identity:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager');
