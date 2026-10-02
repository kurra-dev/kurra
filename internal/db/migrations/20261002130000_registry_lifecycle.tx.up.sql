SET statement_timeout = 0;

-- Registry removal is a soft delete with a restore window, followed by a
-- purge of the content. The row is kept in every state so the slug is never
-- reused.
ALTER TABLE registries
    ADD COLUMN retention_days integer NOT NULL DEFAULT 30
        CONSTRAINT registries_retention_days_range CHECK (retention_days BETWEEN 1 AND 3650),
    ADD COLUMN purged_at timestamptz;

ALTER TABLE registries DROP CONSTRAINT registries_state_check;
ALTER TABLE registries ADD CONSTRAINT registries_state_check
    CHECK (state IN ('active', 'removed', 'purged'));

ALTER TABLE registries ADD CONSTRAINT registries_state_timestamps CHECK (
    (state = 'active' AND deleted_at IS NULL AND purged_at IS NULL)
    OR (state = 'removed' AND deleted_at IS NOT NULL AND purged_at IS NULL)
    OR (state = 'purged' AND deleted_at IS NOT NULL AND purged_at IS NOT NULL)
);
