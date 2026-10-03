SET statement_timeout = 0;

-- Discards the chart metadata of hosted Helm registries. The charts stay in the
-- OCI engine's tables and in storage.
DROP TABLE IF EXISTS helm_chart_versions;
DROP TABLE IF EXISTS helm_chart_repos;
DROP INDEX IF EXISTS registries_helm_slug_idx;
