SET statement_timeout = 0;

-- last_checked_at: last time a delta pass looked at the ecosystem, even when
-- it found nothing new. bootstrap_attempted_at / bootstrap_failures drive
-- retry backoff for an initial load that keeps failing.
ALTER TABLE osv_ecosystem_sync_state
    ADD COLUMN last_checked_at         timestamptz,
    ADD COLUMN bootstrap_attempted_at  timestamptz,
    ADD COLUMN bootstrap_failures      integer NOT NULL DEFAULT 0;
