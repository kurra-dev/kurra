SET statement_timeout = 0;

-- Every refusal is a block now that quarantine is gone, so the decision
-- column carries nothing.
ALTER TABLE blocked_artifacts DROP COLUMN decision;
