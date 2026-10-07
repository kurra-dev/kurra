SET statement_timeout = 0;

ALTER TABLE usage_daily_counters
    DROP COLUMN bytes_redirected;
