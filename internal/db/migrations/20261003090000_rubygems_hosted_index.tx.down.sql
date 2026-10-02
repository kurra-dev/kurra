SET statement_timeout = 0;

ALTER TABLE rubygems_package_versions ADD COLUMN IF NOT EXISTS yanked boolean NOT NULL DEFAULT false;
