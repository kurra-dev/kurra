DROP TABLE IF EXISTS api_token_registries;
ALTER TABLE api_tokens DROP COLUMN IF EXISTS registry_scope;
DROP TABLE IF EXISTS api_token_permissions;
ALTER TABLE api_tokens DROP CONSTRAINT IF EXISTS api_tokens_id_tenant_key;
