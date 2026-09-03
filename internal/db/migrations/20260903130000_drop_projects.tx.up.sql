SET statement_timeout = 0;

-- Project never gained real product use — no dedicated config, no admin
-- UI beyond a bare create endpoint, every deployment ran tenant-wide
-- (project_id NULL) in practice. See the architecture doc. Drops
-- project_id from every table that carried it, and the projects table
-- itself.

DROP INDEX idx_usage_daily_counters_key;
ALTER TABLE usage_daily_counters DROP COLUMN project_id;
CREATE UNIQUE INDEX idx_usage_daily_counters_key
    ON usage_daily_counters (tenant_id, ecosystem, day);

ALTER TABLE cached_artifacts DROP COLUMN project_id;
ALTER TABLE api_tokens DROP COLUMN project_id;

DROP TABLE projects;
