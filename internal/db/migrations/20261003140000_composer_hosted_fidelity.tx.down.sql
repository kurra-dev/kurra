SET statement_timeout = 0;

DROP INDEX IF EXISTS idx_composer_package_versions_spelling;
DROP INDEX IF EXISTS idx_composer_package_versions_dev_ready;
DROP INDEX IF EXISTS idx_composer_package_versions_dev_pending;
DROP INDEX IF EXISTS idx_composer_package_versions_release;

-- Superseded uploads cannot be held under the stricter keys: drop them.
DELETE FROM composer_package_versions WHERE state = 'superseded';
ALTER TABLE composer_package_versions ADD CONSTRAINT composer_package_versions_package_id_version_key UNIQUE (package_id, version);
ALTER TABLE composer_package_versions ADD CONSTRAINT composer_package_versions_package_id_version_key_key UNIQUE (package_id, version_key);

ALTER TABLE composer_package_versions DROP CONSTRAINT IF EXISTS composer_package_versions_state_check;
ALTER TABLE composer_package_versions ADD CONSTRAINT composer_package_versions_state_check
    CHECK (state IN ('pending', 'ready', 'removed', 'purged'));

ALTER TABLE composer_package_versions DROP COLUMN IF EXISTS published_at;
ALTER TABLE composer_packages DROP COLUMN IF EXISTS replacement;
ALTER TABLE composer_packages DROP COLUMN IF EXISTS abandoned;
ALTER TABLE composer_packages DROP COLUMN IF EXISTS revision;
