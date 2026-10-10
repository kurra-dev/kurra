SET statement_timeout = 0;

-- A file can also be refused because the content scan found something the
-- policy blocks.
ALTER TABLE blocked_artifacts
    DROP CONSTRAINT blocked_artifacts_gate_check,
    ADD CONSTRAINT blocked_artifacts_gate_check
        CHECK (gate IN ('governance', 'advisory', 'advisory_unavailable', 'license', 'reputation', 'min_age', 'signature', 'attestation', 'scan'));
