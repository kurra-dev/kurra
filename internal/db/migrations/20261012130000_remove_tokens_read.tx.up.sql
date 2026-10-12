SET statement_timeout = 0;

-- Drops tokens:read. No route lists a tenant's tokens any more, so the key
-- grants nothing. Every role and token grant of it is removed with it.

DELETE FROM api_token_permissions WHERE permission_key = 'tokens:read';

DELETE FROM role_permissions WHERE permission_key = 'tokens:read';

DELETE FROM permissions WHERE key = 'tokens:read';
