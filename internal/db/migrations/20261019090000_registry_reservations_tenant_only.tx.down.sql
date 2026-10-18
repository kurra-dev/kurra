SET statement_timeout = 0;

DELETE FROM registry_reserved_names WHERE tenant_only;

DROP INDEX registry_reserved_names_tenant_pattern_key;
DROP INDEX registry_reserved_names_org_pattern_key;

ALTER TABLE registry_reserved_names
    ADD CONSTRAINT registry_reserved_names_org_pattern_key
        UNIQUE (organization_id, ecosystem, pattern_normalized);

ALTER TABLE registry_reserved_names
    DROP COLUMN tenant_only;
