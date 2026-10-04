SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'apk_packages:write';
DELETE FROM permissions WHERE key = 'apk_packages:write';
