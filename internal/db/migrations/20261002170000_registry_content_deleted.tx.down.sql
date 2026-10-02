SET statement_timeout = 0;

DROP INDEX IF EXISTS registries_purge_pending_idx;
DROP INDEX IF EXISTS registries_removed_idx;
ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_content_deleted_state;
ALTER TABLE registries DROP COLUMN IF EXISTS content_deleted_at;
