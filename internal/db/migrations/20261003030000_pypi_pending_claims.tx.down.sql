SET statement_timeout = 0;

DROP INDEX IF EXISTS idx_pypi_package_files_pending;
ALTER TABLE pypi_package_files DROP CONSTRAINT IF EXISTS pypi_package_files_pending_since_check;
