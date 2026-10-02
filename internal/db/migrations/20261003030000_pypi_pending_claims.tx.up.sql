SET statement_timeout = 0;

-- A pending file row exists only while an upload is in flight. A pending row
-- must say since when, so the reaper can tell a crashed upload from a live
-- one.
UPDATE pypi_package_files SET pending_since = created_at WHERE state = 'pending' AND pending_since IS NULL;
ALTER TABLE pypi_package_files ADD CONSTRAINT pypi_package_files_pending_since_check
    CHECK (state <> 'pending' OR pending_since IS NOT NULL);

CREATE INDEX idx_pypi_package_files_pending ON pypi_package_files (pending_since) WHERE state = 'pending';
