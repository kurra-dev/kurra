SET statement_timeout = 0;

-- Restoring the references fails while any of these columns holds the id of a
-- mirror registry, which is not a row of oci_upstreams: the down migration is
-- only safe before Docker mirrors exist in an environment.
ALTER TABLE cached_artifacts
    ADD CONSTRAINT cached_artifacts_upstream_id_fkey
    FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;
ALTER TABLE oci_image_tags
    ADD CONSTRAINT oci_image_tags_upstream_id_fkey
    FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;
ALTER TABLE oci_manifest_entries
    ADD CONSTRAINT oci_manifest_entries_upstream_id_fkey
    FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;
ALTER TABLE oci_image_config_history
    ADD CONSTRAINT oci_image_config_history_upstream_id_fkey
    FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;
ALTER TABLE oci_helm_chart_metadata
    ADD CONSTRAINT oci_helm_chart_metadata_upstream_id_fkey
    FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;

DO $$
BEGIN
    IF to_regclass('upstream_ip_allowlist') IS NOT NULL THEN
        ALTER TABLE upstream_ip_allowlist
            ADD CONSTRAINT upstream_ip_allowlist_upstream_id_fkey
            FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;
    END IF;
    IF to_regclass('upstream_token_scopes') IS NOT NULL THEN
        ALTER TABLE upstream_token_scopes
            ADD CONSTRAINT upstream_token_scopes_upstream_id_fkey
            FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;
    END IF;
    IF to_regclass('sbom_documents') IS NOT NULL THEN
        ALTER TABLE sbom_documents
            ADD CONSTRAINT sbom_documents_upstream_id_fkey
            FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE SET NULL;
    END IF;
END $$;
