SET statement_timeout = 0;

ALTER TABLE nuget_package_versions DROP COLUMN IF EXISTS deprecation;
ALTER TABLE nuget_package_versions DROP COLUMN IF EXISTS published_at;
ALTER TABLE nuget_packages DROP COLUMN IF EXISTS revision;
