-- RBAC redesign, Phase 3 cutover — see the RBAC model review.
-- role_id is now populated on every create/role-change path (application
-- code shipped ahead of this migration — see that document's task list)
-- and every role-display read (auth/postgres.VerifyToken/ListTokens,
-- tenancy/postgres.GetMembership, session/postgres.Verify) resolves the
-- display role name via the role_id join, not this table's `role` enum
-- column. Safe to make role_id required and drop the legacy column/type
-- entirely.

-- Defensive: catch any row a prior bug, manual insert, or a gap in the
-- application-code rollout left with a null role_id despite Phase 1's
-- one-time backfill — map it from its own (still-present, for one more
-- statement) `role` enum value before that column disappears below. A
-- role name with no matching system role here is a data integrity
-- problem this migration should surface loudly (the subsequent SET NOT
-- NULL will fail), not paper over.
UPDATE memberships m
SET role_id = r.id
FROM roles r
WHERE m.role_id IS NULL AND r.tenant_id IS NULL AND r.name = m.role::text;

UPDATE api_tokens t
SET role_id = r.id
FROM roles r
WHERE t.role_id IS NULL AND r.tenant_id IS NULL AND r.name = t.role::text;

ALTER TABLE memberships ALTER COLUMN role_id SET NOT NULL;
ALTER TABLE api_tokens  ALTER COLUMN role_id SET NOT NULL;

ALTER TABLE memberships DROP COLUMN role;
ALTER TABLE api_tokens  DROP COLUMN role;

DROP TYPE membership_role;
