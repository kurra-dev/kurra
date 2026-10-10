SET statement_timeout = 0;

-- What verifying the build attestation an upstream published beside a cached
-- file found, for an ecosystem that also has a registry signature (sig_*).
-- att_state is empty until a verification ran. att_key_id names the publisher
-- the attestation proved. att_verified_digest counts only while it equals the
-- row's sri, so replacing the file's bytes leaves a stale judgement that is
-- ignored.
ALTER TABLE cached_artifacts
    ADD COLUMN att_state           text NOT NULL DEFAULT '',
    ADD COLUMN att_key_id          text NOT NULL DEFAULT '',
    ADD COLUMN att_reason          text NOT NULL DEFAULT '',
    ADD COLUMN att_verified_digest text NOT NULL DEFAULT '',
    ADD COLUMN att_verified_at     timestamptz;
