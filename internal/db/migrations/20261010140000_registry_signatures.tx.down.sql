SET statement_timeout = 0;

DROP TABLE upstream_signing_keys;

ALTER TABLE cached_artifacts
    DROP COLUMN sig_state,
    DROP COLUMN sig_key_id,
    DROP COLUMN sig_reason,
    DROP COLUMN sig_verified_digest,
    DROP COLUMN sig_verified_at;
