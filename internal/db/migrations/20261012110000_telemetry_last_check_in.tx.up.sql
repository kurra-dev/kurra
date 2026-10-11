SET statement_timeout = 0;

-- When the deployment last reported successfully, so a restart can tell a
-- fresh start from a crash loop. NULL means it has never reported.
ALTER TABLE telemetry_state ADD COLUMN last_check_in_at timestamptz;
