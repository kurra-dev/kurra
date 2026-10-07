SET statement_timeout = 0;

-- When a version refused for being too new clears the minimum release age;
-- the entry resolves once it passes. NULL when unknown or not age-related.
ALTER TABLE blocked_artifacts ADD COLUMN available_at timestamptz;
