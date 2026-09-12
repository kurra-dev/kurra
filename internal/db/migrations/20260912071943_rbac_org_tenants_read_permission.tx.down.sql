-- Reverses this migration's up side. permission_key's FK from
-- role_permissions is ON DELETE RESTRICT (decision 8), so the
-- role_permissions rows must be removed before the permissions row.

DELETE FROM role_permissions WHERE permission_key = 'org_tenants:read';
DELETE FROM permissions WHERE key = 'org_tenants:read';
