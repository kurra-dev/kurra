SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'terraform_modules:write';
DELETE FROM permissions WHERE key = 'terraform_modules:write';
