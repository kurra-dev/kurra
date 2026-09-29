SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'rpm_packages:write';
DELETE FROM permissions WHERE key = 'rpm_packages:write';
