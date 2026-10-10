SET statement_timeout = 0;

-- Gates are validated against policy.Gates where a refusal is recorded. A
-- list in a CHECK needed a migration for every new gate and added nothing the
-- code does not already enforce.
ALTER TABLE blocked_artifacts
    DROP CONSTRAINT blocked_artifacts_gate_check;
