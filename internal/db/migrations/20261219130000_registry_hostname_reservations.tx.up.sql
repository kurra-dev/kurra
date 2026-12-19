SET statement_timeout = 0;

-- Every host under the registry base domain that was ever handed out, and to
-- which organization. Clients and DNS records go on naming a host after its
-- registry is gone, so no other organization may be given it. There is no
-- foreign key: a reservation outlives the tenant, whose purge takes the
-- registry_hostnames rows with it, and the organization.
CREATE TABLE registry_hostname_reservations (
    hostname        text PRIMARY KEY,
    organization_id uuid NOT NULL,
    reserved_at     timestamptz NOT NULL DEFAULT now()
);

-- Reserves p_hostname to the tenant's organization, or fails as a duplicate
-- key when it is another's.
CREATE FUNCTION reserve_registry_hostname(p_hostname text, p_tenant_id uuid) RETURNS void AS $$
BEGIN
    INSERT INTO registry_hostname_reservations AS r (hostname, organization_id)
    SELECT p_hostname, t.organization_id FROM tenants t WHERE t.id = p_tenant_id
    ON CONFLICT (hostname) DO UPDATE SET hostname = r.hostname
        WHERE r.organization_id = EXCLUDED.organization_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'registry_hostnames: the hostname is reserved to another organization'
            USING ERRCODE = 'unique_violation';
    END IF;
END;
$$ LANGUAGE plpgsql;

-- In the database, so that it also holds for a replica of the previous version
-- during an upgrade. A custom host is reserved by the server, which knows the
-- base domain.
CREATE FUNCTION registry_hostnames_reserve_platform() RETURNS trigger AS $$
BEGIN
    PERFORM reserve_registry_hostname(NEW.hostname, NEW.tenant_id);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER registry_hostnames_reserve_platform
    BEFORE INSERT ON registry_hostnames
    FOR EACH ROW
    WHEN (NEW.kind = 'platform')
    EXECUTE FUNCTION registry_hostnames_reserve_platform();

-- Hosts handed out so far. A custom one is under the base domain when it is
-- under the domain some platform host is.
INSERT INTO registry_hostname_reservations (hostname, organization_id, reserved_at)
SELECT h.hostname, t.organization_id, h.created_at
  FROM registry_hostnames h
  JOIN tenants t ON t.id = h.tenant_id
 WHERE h.kind = 'platform'
    OR substr(h.hostname, strpos(h.hostname, '.')) IN (
        SELECT substr(p.hostname, strpos(p.hostname, '.')) FROM registry_hostnames p WHERE p.kind = 'platform'
    );

-- Hosts of tenants already purged, from the audit log, which outlives them.
-- A registry kurra made itself has no event there. A host someone holds now
-- stays theirs.
INSERT INTO registry_hostname_reservations (hostname, organization_id, reserved_at)
SELECT DISTINCT ON (c.hostname) c.hostname, p.organization_id::uuid, c.created_at
  FROM (
        SELECT e.tenant_id, e.created_at, (e.metadata->>'slug') || d.domain AS hostname
          FROM audit_events e
         CROSS JOIN (
                SELECT DISTINCT substr(hostname, strpos(hostname, '.')) AS domain
                  FROM registry_hostnames WHERE kind = 'platform'
               ) d
         WHERE e.action = 'registry.create'
           AND (e.metadata->>'ecosystem' IN ('docker', 'terraform')
                OR (e.metadata->>'ecosystem' = 'helm' AND e.metadata->'settings'->>'oci' = 'true'))
        UNION ALL
        SELECT e.tenant_id, e.created_at,
               CASE e.action WHEN 'registry.create' THEN e.metadata->>'hostname'
                             ELSE e.metadata->'changes'->'hostname'->>'new' END
          FROM audit_events e
         WHERE e.action IN ('registry.create', 'registry.hostname_change')
       ) c
  JOIN (
        SELECT DISTINCT tenant_id, organization_id
          FROM audit_events
         WHERE action IN ('tenant.purge', 'tenant.purge_complete') AND organization_id <> ''
       ) p ON p.tenant_id = c.tenant_id
 WHERE substr(c.hostname, strpos(c.hostname, '.')) IN (
        SELECT substr(hostname, strpos(hostname, '.')) FROM registry_hostnames WHERE kind = 'platform'
       )
   AND NOT EXISTS (SELECT 1 FROM tenants t WHERE t.id::text = c.tenant_id)
 ORDER BY c.hostname, c.created_at DESC
ON CONFLICT (hostname) DO NOTHING;
