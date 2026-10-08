SET statement_timeout = 0;

-- The cache holds advisories for every ecosystem: npm's from npm's own
-- advisory API, the rest indexed from OSV data.
ALTER TABLE npm_advisory_cache RENAME TO advisory_cache;
ALTER TABLE advisory_cache ALTER COLUMN ecosystem DROP DEFAULT;
ALTER INDEX npm_advisory_cache_pkey RENAME TO advisory_cache_pkey;
ALTER INDEX npm_advisory_cache_checked_at_idx RENAME TO advisory_cache_checked_at_idx;
