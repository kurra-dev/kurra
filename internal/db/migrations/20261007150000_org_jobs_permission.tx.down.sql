SET statement_timeout = 0;

DELETE FROM api_token_permissions WHERE permission_key IN ('org_jobs:read', 'org_jobs:write');
DELETE FROM permissions WHERE key IN ('org_jobs:read', 'org_jobs:write');
