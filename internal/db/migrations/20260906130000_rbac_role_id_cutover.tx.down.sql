-- Reverses this migration's up side: re-adds membership_role and the
-- `role` enum column on both tables (backfilled from the role_id join,
-- the reverse direction of the up side's own backfill), and makes
-- role_id nullable again. Rolling back further than this migration (to
-- before role_id existed at all) is 20260905232415_rbac_permissions_roles'
-- own down migration's
-- concern, not this one's.
CREATE TYPE membership_role AS ENUM ('admin', 'security_manager', 'member', 'read_only', 'auditor');

ALTER TABLE memberships ADD COLUMN role membership_role;
ALTER TABLE api_tokens  ADD COLUMN role membership_role;

UPDATE memberships m
SET role = r.name::membership_role
FROM roles r
WHERE r.id = m.role_id;

UPDATE api_tokens t
SET role = r.name::membership_role
FROM roles r
WHERE r.id = t.role_id;

ALTER TABLE memberships ALTER COLUMN role SET NOT NULL;
ALTER TABLE api_tokens  ALTER COLUMN role SET NOT NULL;

ALTER TABLE memberships ALTER COLUMN role_id DROP NOT NULL;
ALTER TABLE api_tokens  ALTER COLUMN role_id DROP NOT NULL;
