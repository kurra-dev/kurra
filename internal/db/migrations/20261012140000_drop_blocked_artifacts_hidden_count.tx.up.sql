SET statement_timeout = 0;

-- Listings no longer leave a refused version out, so there is nothing to count.
ALTER TABLE blocked_artifacts DROP COLUMN IF EXISTS hidden_count;
