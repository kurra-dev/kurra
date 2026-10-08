SET statement_timeout = 0;

ALTER TABLE blocked_artifacts
    ADD COLUMN decision text NOT NULL DEFAULT 'block' CHECK (decision IN ('quarantine', 'block'));
