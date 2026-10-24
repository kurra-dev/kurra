SET statement_timeout = 0;

ALTER TABLE osv_ecosystem_sync_state
    DROP COLUMN IF EXISTS bootstrap_failures,
    DROP COLUMN IF EXISTS bootstrap_attempted_at,
    DROP COLUMN IF EXISTS last_checked_at;
