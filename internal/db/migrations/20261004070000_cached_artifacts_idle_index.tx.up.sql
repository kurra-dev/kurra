SET statement_timeout = 0;

-- The job that evicts mirror cache files nobody has fetched for a while looks
-- them up by ecosystem and last access.
CREATE INDEX IF NOT EXISTS cached_artifacts_idle_idx ON cached_artifacts (ecosystem, last_accessed_at);
