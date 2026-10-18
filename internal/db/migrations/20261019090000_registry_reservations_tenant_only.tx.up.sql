SET statement_timeout = 0;

-- A reservation made without organization authority binds only its own
-- tenant's mirrors; one an organization admin makes binds every tenant's.
-- Existing reservations keep the organization-wide effect they had. Equal
-- patterns are unique per organization among the organization-wide ones and
-- per tenant among a tenant's own; overlap between the two kinds is checked
-- by the store under its advisory lock.
ALTER TABLE registry_reserved_names
    ADD COLUMN tenant_only boolean NOT NULL DEFAULT false;

ALTER TABLE registry_reserved_names
    DROP CONSTRAINT registry_reserved_names_org_pattern_key;

CREATE UNIQUE INDEX registry_reserved_names_org_pattern_key
    ON registry_reserved_names (organization_id, ecosystem, pattern_normalized)
    WHERE NOT tenant_only;

CREATE UNIQUE INDEX registry_reserved_names_tenant_pattern_key
    ON registry_reserved_names (tenant_id, ecosystem, pattern_normalized)
    WHERE tenant_only;
