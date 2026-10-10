SET statement_timeout = 0;

ALTER TABLE cached_artifacts
    DROP COLUMN att_state,
    DROP COLUMN att_key_id,
    DROP COLUMN att_reason,
    DROP COLUMN att_verified_digest,
    DROP COLUMN att_verified_at;
