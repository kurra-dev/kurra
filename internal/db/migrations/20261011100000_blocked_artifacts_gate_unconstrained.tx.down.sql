SET statement_timeout = 0;

DELETE FROM blocked_artifacts
    WHERE gate NOT IN ('governance', 'advisory', 'advisory_unavailable', 'license', 'reputation', 'min_age', 'signature', 'attestation', 'scan');

ALTER TABLE blocked_artifacts
    ADD CONSTRAINT blocked_artifacts_gate_check
        CHECK (gate IN ('governance', 'advisory', 'advisory_unavailable', 'license', 'reputation', 'min_age', 'signature', 'attestation', 'scan'));
