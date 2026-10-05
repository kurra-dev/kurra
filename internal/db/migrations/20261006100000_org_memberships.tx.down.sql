SET statement_timeout = 0;

-- The enterprise migration 20260901090000_org_memberships also creates
-- org_memberships. While it is still applied the table stays, and only
-- this migration's role check is dropped. The owners the up side
-- backfilled cannot be told apart from owners granted later, so they stay
-- too. Without it, the table and every membership go.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM bun_migrations WHERE name = '20260901090000') THEN
        ALTER TABLE org_memberships DROP CONSTRAINT IF EXISTS org_memberships_role_check;
    ELSE
        DROP TABLE IF EXISTS org_memberships;
    END IF;
END $$;
