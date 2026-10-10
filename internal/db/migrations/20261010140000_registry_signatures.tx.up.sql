SET statement_timeout = 0;

-- What verifying the upstream registry's signature for a cached file found.
-- sig_state is empty until a verification ran. sig_verified_digest is the
-- integrity string the judgement covers: it counts only while it equals the
-- row's sri, so replacing the file's bytes leaves a stale judgement that is
-- ignored and the signature is verified again.
ALTER TABLE cached_artifacts
    ADD COLUMN sig_state           text NOT NULL DEFAULT '',
    ADD COLUMN sig_key_id          text NOT NULL DEFAULT '',
    ADD COLUMN sig_reason          text NOT NULL DEFAULT '',
    ADD COLUMN sig_verified_digest text NOT NULL DEFAULT '',
    ADD COLUMN sig_verified_at     timestamptz;

-- The keys a mirror's upstream last published for verifying its signatures,
-- kept so a restart or an upstream outage does not lose them.
CREATE TABLE upstream_signing_keys (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    keys        jsonb NOT NULL,
    fetched_at  timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, registry_id)
);
