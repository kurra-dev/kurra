SET statement_timeout = 0;

ALTER TABLE blocked_artifacts
    ADD COLUMN decision text NOT NULL DEFAULT 'block' CHECK (decision IN ('quarantine', 'block'));
-- The default only fills existing rows; the column had none.
ALTER TABLE blocked_artifacts ALTER COLUMN decision DROP DEFAULT;
