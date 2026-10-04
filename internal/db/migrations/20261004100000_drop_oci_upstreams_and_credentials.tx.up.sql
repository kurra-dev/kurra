SET statement_timeout = 0;

-- Docker and Helm mirrors are registries of the registry model, whose
-- credentials are the shared upstream credentials they reference and whose
-- hostnames are their own. The tables of the earlier model are gone: the OCI
-- upstreams, the ledger of hostnames those and hosted Helm registries
-- claimed, and the per-ecosystem upstream credentials.
DROP TABLE IF EXISTS upstream_credentials;
DROP TABLE IF EXISTS registry_hostname_claims;
DROP TABLE IF EXISTS oci_upstreams;
