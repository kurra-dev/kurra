SET statement_timeout = 0;

-- A pending row exists only while a publish is in flight. It must say since
-- when, so the reaper can tell a crashed publish from a live one.
UPDATE cargo_package_versions SET pending_since = created_at WHERE state = 'pending' AND pending_since IS NULL;
ALTER TABLE cargo_package_versions ADD CONSTRAINT cargo_package_versions_pending_since_check
    CHECK (state <> 'pending' OR pending_since IS NOT NULL);
