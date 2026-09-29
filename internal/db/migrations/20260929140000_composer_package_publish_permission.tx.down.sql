SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'composer_packages:write';
DELETE FROM permissions WHERE key = 'composer_packages:write';
