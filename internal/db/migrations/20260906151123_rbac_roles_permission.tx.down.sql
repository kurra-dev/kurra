-- Reverses this migration's up side. role_permissions rows for these two
-- keys cascade-delete via role_permissions.role_id's FK to roles(id)
-- (ON DELETE CASCADE) — but that's roles being deleted, not permissions;
-- deleting the permissions rows themselves cascades the other direction
-- via permission_key's FK, which is ON DELETE RESTRICT (decision 8), so
-- the role_permissions rows must go first, explicitly.

DELETE FROM role_permissions WHERE permission_key IN ('roles:read', 'roles:write');
DELETE FROM permissions WHERE key IN ('roles:read', 'roles:write');
