SET statement_timeout = 0;

DELETE FROM api_token_permissions
WHERE permission_key IN ('workload_identity:read', 'workload_identity:write');

DELETE FROM role_permissions
WHERE permission_key IN ('workload_identity:read', 'workload_identity:write');

UPDATE permissions
SET scope = 'org',
    description = 'View an organization''s CI workload-identity trust policies.'
WHERE key = 'workload_identity:read';

UPDATE permissions
SET scope = 'org',
    description = 'Create or remove an organization''s CI workload-identity trust policies.'
WHERE key = 'workload_identity:write';
