SET statement_timeout = 0;

DROP TRIGGER IF EXISTS registries_hostname_primary ON registries;
DROP FUNCTION IF EXISTS registries_hostname_is_primary();

-- Put a registry back on its platform host before the immutability rule
-- returns, so the rule is not violated by the restore itself.
ALTER TABLE registries DISABLE TRIGGER registries_identity_immutable;
UPDATE registries r SET hostname = h.hostname
  FROM registry_hostnames h
 WHERE h.registry_id = r.id AND h.kind = 'platform' AND r.hostname IS DISTINCT FROM h.hostname;
ALTER TABLE registries ENABLE TRIGGER registries_identity_immutable;

CREATE OR REPLACE FUNCTION registries_reject_identity_change() RETURNS trigger AS $$
BEGIN
    IF NEW.slug IS DISTINCT FROM OLD.slug
        OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
        OR NEW.ecosystem IS DISTINCT FROM OLD.ecosystem
        OR NEW.kind IS DISTINCT FROM OLD.kind
        OR NEW.addressing IS DISTINCT FROM OLD.addressing
        OR NEW.hostname IS DISTINCT FROM OLD.hostname THEN
        RAISE EXCEPTION 'registries: slug, tenant, ecosystem, kind, addressing and hostname are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE UNIQUE INDEX registries_hostname_idx
    ON registries (hostname) WHERE addressing = 'hostname';

DROP TABLE IF EXISTS registry_hostnames;
