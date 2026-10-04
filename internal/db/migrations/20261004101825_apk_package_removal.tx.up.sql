SET statement_timeout = 0;

-- Removal of a hosted apk package. An administrator removes a package softly:
-- removed_at and removed_by are set, the package is no longer listed in any
-- repository or downloadable, and it can be restored within the registry's
-- retention. A purge sets purged_at and deletes the file nothing else
-- references; the row stays so that the name and version are never reused.
ALTER TABLE apk_packages
    ADD COLUMN IF NOT EXISTS removed_at timestamptz,
    ADD COLUMN IF NOT EXISTS removed_by text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS purged_at  timestamptz;

-- Finds the rows that still reference a stored file.
CREATE INDEX IF NOT EXISTS idx_apk_packages_content ON apk_packages(registry_id, sha256);
