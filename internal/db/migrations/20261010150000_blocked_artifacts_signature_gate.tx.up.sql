SET statement_timeout = 0;

-- A version can also be refused because its registry signature is missing or
-- does not verify.
ALTER TABLE blocked_artifacts
    DROP CONSTRAINT blocked_artifacts_gate_check,
    ADD CONSTRAINT blocked_artifacts_gate_check
        CHECK (gate IN ('governance', 'advisory', 'advisory_unavailable', 'license', 'reputation', 'min_age', 'signature'));
