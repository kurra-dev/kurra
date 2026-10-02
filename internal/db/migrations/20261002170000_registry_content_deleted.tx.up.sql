SET statement_timeout = 0;

-- A purge marks the registry purged first and deletes its content after, so
-- a crash between the two leaves a purged registry whose content may still
-- exist. content_deleted_at records that the content delete finished; the
-- retention job retries every purged registry that does not have it.
ALTER TABLE registries
    ADD COLUMN content_deleted_at timestamptz,
    ADD CONSTRAINT registries_content_deleted_state CHECK (
        content_deleted_at IS NULL OR state = 'purged'
    );

-- The retention job looks for removed registries past their retention and
-- for purged ones whose content delete is unfinished.
CREATE INDEX registries_removed_idx ON registries (deleted_at) WHERE state = 'removed';
CREATE INDEX registries_purge_pending_idx ON registries (purged_at)
    WHERE state = 'purged' AND content_deleted_at IS NULL;
