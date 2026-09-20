SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'go_modules:write';
DELETE FROM permissions WHERE key = 'go_modules:write';
