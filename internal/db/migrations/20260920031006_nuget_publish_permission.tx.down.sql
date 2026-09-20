SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'nuget:publish';
DELETE FROM permissions WHERE key = 'nuget:publish';
