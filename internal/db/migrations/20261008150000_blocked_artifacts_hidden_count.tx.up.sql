SET statement_timeout = 0;

-- block_count counts refused downloads only; hidden_count counts package
-- listings that left the refused version out.
ALTER TABLE blocked_artifacts ADD COLUMN hidden_count bigint NOT NULL DEFAULT 0;
