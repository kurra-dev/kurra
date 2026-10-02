SET statement_timeout = 0;

ALTER TABLE cargo_package_versions DROP CONSTRAINT IF EXISTS cargo_package_versions_pending_since_check;
