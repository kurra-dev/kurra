SET statement_timeout = 0;

-- Bytes clients downloaded straight from the tenant's storage after a 307,
-- kept apart from bytes_served (bytes streamed through kurra) so both
-- delivery modes can be metered.
ALTER TABLE usage_daily_counters
    ADD COLUMN bytes_redirected bigint NOT NULL DEFAULT 0;
