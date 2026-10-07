SET statement_timeout = 0;

DELETE FROM api_token_permissions WHERE permission_key IN ('service_principals:read', 'service_principals:write');
DELETE FROM role_permissions WHERE permission_key IN ('service_principals:read', 'service_principals:write');
DELETE FROM permissions WHERE key IN ('service_principals:read', 'service_principals:write');

-- Tokens of a service principal have no owner without it.
DELETE FROM api_tokens WHERE service_principal_id IS NOT NULL;

ALTER TABLE api_tokens
    DROP CONSTRAINT api_tokens_single_owner,
    DROP CONSTRAINT api_tokens_service_principal_fkey,
    DROP COLUMN service_principal_id;

DROP TABLE service_principals;
