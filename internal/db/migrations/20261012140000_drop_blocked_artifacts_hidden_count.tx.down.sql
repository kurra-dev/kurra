SET statement_timeout = 0;

ALTER TABLE blocked_artifacts ADD COLUMN IF NOT EXISTS hidden_count bigint NOT NULL DEFAULT 0;
