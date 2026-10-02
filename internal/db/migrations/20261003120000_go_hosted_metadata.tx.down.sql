SET statement_timeout = 0;

ALTER TABLE go_module_versions DROP COLUMN IF EXISTS commit_time;
ALTER TABLE go_module_versions DROP COLUMN IF EXISTS published_at;
