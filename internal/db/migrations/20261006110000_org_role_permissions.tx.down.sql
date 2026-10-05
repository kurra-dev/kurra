SET statement_timeout = 0;

-- Restores the org-scoped grants the system roles held before. Org keys
-- removed from API tokens are not restored: nothing records which tokens
-- held them.

DELETE FROM api_token_permissions
WHERE permission_key IN ('org_memberships:read', 'sso_connections:read', 'org_audit:read');
DELETE FROM role_permissions
WHERE permission_key IN ('org_memberships:read', 'sso_connections:read', 'org_audit:read');
DELETE FROM permissions
WHERE key IN ('org_memberships:read', 'sso_connections:read', 'org_audit:read');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
JOIN permissions p ON p.scope = 'org' AND (
       r.name = 'admin'
    OR (r.name IN ('publisher', 'reader', 'security_manager')
        AND p.key IN ('organizations:read', 'org_tenants:read', 'org_settings:read', 'entitlements:read'))
    OR (r.name IN ('auditor', 'security_manager')
        AND p.key IN ('organizations:read', 'org_tenants:read', 'network_allowlist:read', 'workload_identity:read'))
)
WHERE r.tenant_id IS NULL
ON CONFLICT (role_id, permission_key) DO NOTHING;
