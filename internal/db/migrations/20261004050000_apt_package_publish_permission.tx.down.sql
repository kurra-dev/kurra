SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'apt_packages:write';
DELETE FROM permissions WHERE key = 'apt_packages:write';
