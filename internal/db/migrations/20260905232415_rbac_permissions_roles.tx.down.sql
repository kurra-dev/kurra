-- Reverses the table/column additions from this migration's up side.
-- The two membership_role enum values it added (security_manager,
-- auditor) cannot be removed — Postgres has no ALTER TYPE ... DROP
-- VALUE — so they're left in place; an unused enum value is harmless.

ALTER TABLE api_tokens  DROP COLUMN IF EXISTS role_id;
ALTER TABLE memberships DROP COLUMN IF EXISTS role_id;

DROP TABLE IF EXISTS role_permissions;
DROP TABLE IF EXISTS roles;
DROP TABLE IF EXISTS permissions;
