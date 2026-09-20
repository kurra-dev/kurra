SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'cargo:publish';
DELETE FROM permissions WHERE key = 'cargo:publish';
