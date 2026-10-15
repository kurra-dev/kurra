SET statement_timeout = 0;

ALTER TABLE helm_chart_versions
    DROP COLUMN sig_verified_at,
    DROP COLUMN sig_reason,
    DROP COLUMN sig_key_id,
    DROP COLUMN sig_state;
