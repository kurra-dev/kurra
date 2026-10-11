SET statement_timeout = 0;

ALTER TABLE telemetry_state DROP COLUMN IF EXISTS last_check_in_at;
