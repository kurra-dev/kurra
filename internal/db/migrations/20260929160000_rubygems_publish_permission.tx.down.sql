SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'rubygems:publish';
DELETE FROM permissions WHERE key = 'rubygems:publish';
