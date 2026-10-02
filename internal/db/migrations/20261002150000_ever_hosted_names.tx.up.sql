SET statement_timeout = 0;

-- Every name ever published to a hosted registry of a tenant, kept for the
-- life of the tenant: a mirror of the tenant never serves such a name, even
-- after the content is purged or the registry removed. name_key is the
-- ecosystem's normalised name (Maven: groupId:artifactId). An admin can
-- delete a row to release the name.
CREATE TABLE ever_hosted_names (
    tenant_id          uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ecosystem          text NOT NULL,
    name_key           text NOT NULL CHECK (name_key <> ''),
    first_registry_id  uuid NOT NULL,
    first_published_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, ecosystem, name_key),
    -- The registry that first published the name is a registry of the same
    -- tenant and ecosystem.
    CONSTRAINT ever_hosted_names_registry_fk
        FOREIGN KEY (first_registry_id, tenant_id, ecosystem)
        REFERENCES registries (id, tenant_id, ecosystem)
);
