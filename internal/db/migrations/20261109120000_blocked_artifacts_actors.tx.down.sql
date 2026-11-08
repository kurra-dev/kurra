SET statement_timeout = 0;

ALTER TABLE blocked_artifacts
    DROP COLUMN IF EXISTS resolution,
    DROP COLUMN IF EXISTS resolved_by,
    DROP COLUMN IF EXISTS blocked_by;
