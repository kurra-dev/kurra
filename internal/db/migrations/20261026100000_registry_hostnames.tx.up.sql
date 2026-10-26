SET statement_timeout = 0;

-- Every host a hostname-addressed registry is reached on. The platform host
-- (<slug>.<base domain>) is made with the registry and never goes away; a
-- custom host is one the tenant chose. All hosts serve; exactly one is the
-- primary, the one kurra tells clients to use. registries.hostname is a copy
-- of the primary.
CREATE TABLE registry_hostnames (
    hostname    text PRIMARY KEY,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    kind        text NOT NULL CHECK (kind IN ('platform', 'custom')),
    is_primary  boolean NOT NULL,
    -- Set when the host's DNS was last confirmed to point at the registry.
    verified_at          timestamptz,
    verify_failing_since timestamptz,
    -- A released host under the base domain stops serving but stays reserved
    -- to its tenant.
    released_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT registry_hostnames_only_custom_released CHECK (
        kind = 'custom' OR released_at IS NULL
    ),
    CONSTRAINT registry_hostnames_released_not_primary CHECK (
        released_at IS NULL OR NOT is_primary
    )
);

CREATE UNIQUE INDEX registry_hostnames_primary_idx
    ON registry_hostnames (registry_id) WHERE is_primary;
CREATE UNIQUE INDEX registry_hostnames_platform_idx
    ON registry_hostnames (registry_id) WHERE kind = 'platform';
CREATE INDEX registry_hostnames_registry_idx ON registry_hostnames (registry_id);
CREATE INDEX registry_hostnames_tenant_idx ON registry_hostnames (tenant_id);

INSERT INTO registry_hostnames (hostname, registry_id, tenant_id, kind, is_primary, created_at)
SELECT hostname, id, tenant_id, 'platform', true, created_at
  FROM registries
 WHERE addressing = 'hostname';

-- The ledger's primary key is what keeps a host unique now; registries.hostname
-- holds a primary that is already unique there.
DROP INDEX registries_hostname_idx;

-- The hostname of a registry can now change, to another host of its own.
CREATE OR REPLACE FUNCTION registries_reject_identity_change() RETURNS trigger AS $$
BEGIN
    IF NEW.slug IS DISTINCT FROM OLD.slug
        OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
        OR NEW.ecosystem IS DISTINCT FROM OLD.ecosystem
        OR NEW.kind IS DISTINCT FROM OLD.kind
        OR NEW.addressing IS DISTINCT FROM OLD.addressing THEN
        RAISE EXCEPTION 'registries: slug, tenant, ecosystem, kind and addressing are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Checked at commit, so a registry and its hosts can be written in any order
-- inside one transaction.
CREATE FUNCTION registries_hostname_is_primary() RETURNS trigger AS $$
BEGIN
    IF NEW.hostname IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM registry_hostnames h
         WHERE h.hostname = NEW.hostname AND h.registry_id = NEW.id
           AND h.is_primary AND h.released_at IS NULL
    ) THEN
        RAISE EXCEPTION 'registries: hostname must be the registry''s primary hostname';
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE CONSTRAINT TRIGGER registries_hostname_primary
    AFTER INSERT OR UPDATE OF hostname ON registries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION registries_hostname_is_primary();
