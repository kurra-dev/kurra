SET statement_timeout = 0;

-- Nullable: only an adapter that gets an explicit OS/arch dimension from
-- its own protocol populates this (Terraform's provider download route
-- carries {os}/{arch} as real path params — see
-- internal/api/terraform.go's terraformProviderArchiveHandler). Every
-- other ecosystem leaves it null, same posture as project_id/upstream_id
-- above. Distinct from `path`: path is the whole opaque upstream URL
-- (unique per cached row on its own), platform is a human-readable label
-- for it — "linux_amd64" instead of a filename buried in a long URL.
ALTER TABLE cached_artifacts ADD COLUMN platform text;
