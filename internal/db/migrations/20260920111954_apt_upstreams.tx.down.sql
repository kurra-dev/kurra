SET statement_timeout = 0;

-- Reversing this FK restore will fail if any upstream_credentials row's
-- upstream_id points at an apt_upstreams row by then (rather than
-- oci_upstreams or NULL) — expected: this down migration is only safe
-- to run before apt credentials exist in a given environment, same
-- caveat as any down migration undoing a widened schema.
ALTER TABLE upstream_credentials
    ADD CONSTRAINT upstream_credentials_upstream_id_fkey
    FOREIGN KEY (upstream_id) REFERENCES oci_upstreams(id) ON DELETE CASCADE;

DROP TABLE IF EXISTS apt_upstreams;
