SET statement_timeout = 0;

ALTER TABLE cargo_package_versions DROP COLUMN IF EXISTS published_at;
ALTER TABLE cargo_packages DROP COLUMN IF EXISTS revision;
