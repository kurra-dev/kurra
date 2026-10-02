SET statement_timeout = 0;

-- A purged version keeps its row (and so its place in the unique keys) after
-- its tarball is deleted.
ALTER TABLE npm_package_versions DROP CONSTRAINT npm_package_versions_state_check;
ALTER TABLE npm_package_versions ADD CONSTRAINT npm_package_versions_state_check
    CHECK (state IN ('pending', 'ready', 'removed', 'purged'));

-- A pending row exists only while a publish is in flight. A pending row must
-- say since when, so the reaper can tell a crashed publish from a live one.
UPDATE npm_package_versions SET pending_since = created_at WHERE state = 'pending' AND pending_since IS NULL;
ALTER TABLE npm_package_versions ADD CONSTRAINT npm_package_versions_pending_since_check
    CHECK (state <> 'pending' OR pending_since IS NOT NULL);

CREATE INDEX idx_npm_package_versions_pending ON npm_package_versions (pending_since) WHERE state = 'pending';
