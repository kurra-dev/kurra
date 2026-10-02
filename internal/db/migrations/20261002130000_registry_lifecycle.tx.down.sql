SET statement_timeout = 0;

ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_state_timestamps;
ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_state_check;
UPDATE registries SET state = 'removed', purged_at = NULL WHERE state = 'purged';
ALTER TABLE registries ADD CONSTRAINT registries_state_check CHECK (state IN ('active', 'removed'));
ALTER TABLE registries DROP COLUMN IF EXISTS purged_at;
ALTER TABLE registries DROP COLUMN IF EXISTS retention_days;
