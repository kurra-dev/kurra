SET statement_timeout = 0;

-- The mirror registry that fetched a cached file. Only docker/helm rows
-- named one (upstream_id); the rest were attributed to the public registry
-- of their ecosystem. Nullable: rows written before this column, and
-- hosted registries' files, carry none.
ALTER TABLE cached_artifacts ADD COLUMN registry_id uuid;
