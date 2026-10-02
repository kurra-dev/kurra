SET statement_timeout = 0;

-- When a version became ready: the Time of its .info unless the uploader gave
-- a commit time. Unlike created_at, which is the time of the pending claim,
-- it is set when the upload finishes.
ALTER TABLE go_module_versions ADD COLUMN IF NOT EXISTS published_at timestamptz NOT NULL DEFAULT now();
UPDATE go_module_versions SET published_at = created_at;

-- The commit time the uploader recorded for the version, reported as the Time
-- of its .info. It also orders pseudo-versions when @latest has no tagged
-- version to pick.
ALTER TABLE go_module_versions ADD COLUMN IF NOT EXISTS commit_time timestamptz;
