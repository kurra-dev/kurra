SET statement_timeout = 0;

ALTER TABLE pypi_package_files DROP COLUMN IF EXISTS provenance_sha256;

ALTER TABLE pypi_package_files
    ADD COLUMN IF NOT EXISTS yanked        boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS yanked_reason text NOT NULL DEFAULT '';

ALTER TABLE pypi_releases
    DROP COLUMN IF EXISTS yanked,
    DROP COLUMN IF EXISTS yanked_reason,
    DROP COLUMN IF EXISTS yanked_at,
    DROP COLUMN IF EXISTS yanked_by;

ALTER TABLE pypi_packages DROP COLUMN IF EXISTS revision;
