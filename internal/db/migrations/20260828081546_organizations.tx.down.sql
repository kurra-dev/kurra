DROP TABLE IF EXISTS oci_upstreams;

ALTER TABLE tenants
    DROP COLUMN IF EXISTS organization_id,
    DROP COLUMN IF EXISTS max_upstreams,
    DROP COLUMN IF EXISTS settings;

DROP TABLE IF EXISTS organizations;
