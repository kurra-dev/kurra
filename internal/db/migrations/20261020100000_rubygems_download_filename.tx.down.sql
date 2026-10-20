SET statement_timeout = 0;

DROP INDEX IF EXISTS uq_rubygems_package_versions_filename;
ALTER TABLE rubygems_package_versions DROP COLUMN IF EXISTS filename;
