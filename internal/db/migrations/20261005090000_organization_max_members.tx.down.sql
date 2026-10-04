DROP INDEX IF EXISTS idx_api_tokens_tenant_created_by;
DROP INDEX IF EXISTS idx_sessions_tenant_user;
DROP INDEX IF EXISTS pending_invites_tenant_live_idx;
ALTER TABLE organizations DROP COLUMN IF EXISTS max_members;
