SET statement_timeout = 0;

-- A version can also be refused because its build attestation is missing where
-- one is required, does not verify, or names a publisher the policy does not
-- allow.
ALTER TABLE blocked_artifacts
    DROP CONSTRAINT blocked_artifacts_gate_check,
    ADD CONSTRAINT blocked_artifacts_gate_check
        CHECK (gate IN ('governance', 'advisory', 'advisory_unavailable', 'license', 'reputation', 'min_age', 'signature', 'attestation'));
