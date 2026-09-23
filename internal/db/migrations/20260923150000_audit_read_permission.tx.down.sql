SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'audit:read';
DELETE FROM permissions WHERE key = 'audit:read';
