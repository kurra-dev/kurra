-- Reverses this migration's up side. permission_key's FK from
-- role_permissions is ON DELETE RESTRICT (decision 8), so the
-- role_permissions rows must be removed before the permissions rows.

DELETE FROM role_permissions WHERE permission_key IN ('organizations:read', 'organizations:write', 'tenants:read', 'tenants:write');
DELETE FROM permissions WHERE key IN ('organizations:read', 'organizations:write', 'tenants:read', 'tenants:write');
