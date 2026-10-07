SET statement_timeout = 0;

DELETE FROM api_token_permissions WHERE permission_key = 'org_security:read';
DELETE FROM permissions WHERE key = 'org_security:read';
