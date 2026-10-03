SET statement_timeout = 0;

-- A Docker mirror is a registry of the registry model, and the columns that
-- used to hold the id of a tenant-configured OCI upstream (cache entries,
-- image and chart metadata, upstream access rules, SBOM documents) now hold
-- the id of the mirror registry. The references to oci_upstreams go, because
-- a registry id is not a row of that table; tables that belong to optional
-- features are altered only where they exist.
ALTER TABLE cached_artifacts DROP CONSTRAINT IF EXISTS cached_artifacts_upstream_id_fkey;
ALTER TABLE oci_image_tags DROP CONSTRAINT IF EXISTS oci_image_tags_upstream_id_fkey;
ALTER TABLE oci_manifest_entries DROP CONSTRAINT IF EXISTS oci_manifest_entries_upstream_id_fkey;
ALTER TABLE oci_image_config_history DROP CONSTRAINT IF EXISTS oci_image_config_history_upstream_id_fkey;
ALTER TABLE oci_helm_chart_metadata DROP CONSTRAINT IF EXISTS oci_helm_chart_metadata_upstream_id_fkey;
ALTER TABLE IF EXISTS upstream_ip_allowlist DROP CONSTRAINT IF EXISTS upstream_ip_allowlist_upstream_id_fkey;
ALTER TABLE IF EXISTS upstream_token_scopes DROP CONSTRAINT IF EXISTS upstream_token_scopes_upstream_id_fkey;
ALTER TABLE IF EXISTS sbom_documents DROP CONSTRAINT IF EXISTS sbom_documents_upstream_id_fkey;
