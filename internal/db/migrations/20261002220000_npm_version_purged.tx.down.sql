SET statement_timeout = 0;

DROP INDEX IF EXISTS idx_npm_package_versions_pending;
ALTER TABLE npm_package_versions DROP CONSTRAINT IF EXISTS npm_package_versions_pending_since_check;

UPDATE npm_package_versions SET state = 'removed' WHERE state = 'purged';
ALTER TABLE npm_package_versions DROP CONSTRAINT npm_package_versions_state_check;
ALTER TABLE npm_package_versions ADD CONSTRAINT npm_package_versions_state_check
    CHECK (state IN ('pending', 'ready', 'removed'));
