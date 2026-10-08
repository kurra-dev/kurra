SET statement_timeout = 0;

ALTER INDEX advisory_cache_checked_at_idx RENAME TO npm_advisory_cache_checked_at_idx;
ALTER INDEX advisory_cache_pkey RENAME TO npm_advisory_cache_pkey;
ALTER TABLE advisory_cache ALTER COLUMN ecosystem SET DEFAULT 'npm';
ALTER TABLE advisory_cache RENAME TO npm_advisory_cache;
