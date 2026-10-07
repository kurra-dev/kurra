SET statement_timeout = 0;

ALTER TABLE blocked_artifacts DROP COLUMN IF EXISTS hidden_count;
