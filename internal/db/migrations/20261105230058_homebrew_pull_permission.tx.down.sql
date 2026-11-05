SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key = 'homebrew:pull';
DELETE FROM permissions WHERE key = 'homebrew:pull';
