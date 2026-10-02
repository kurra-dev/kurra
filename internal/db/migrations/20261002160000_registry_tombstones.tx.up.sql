SET statement_timeout = 0;

-- Permanent record that a name and version were removed from a registry.
-- name_key and version_key are the ecosystem's canonical keys, so another
-- spelling of the same release is the same row. A removed row is cleared
-- only when a restore brings the version back; a purged row is never
-- cleared. Rows go with their tenant, and registry rows are never deleted.
CREATE TABLE registry_tombstones (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL,
    ecosystem   text NOT NULL,
    name_key    text NOT NULL CHECK (name_key <> ''),
    version_key text NOT NULL CHECK (version_key <> ''),
    kind        text NOT NULL CHECK (kind IN ('removed', 'purged')),
    reason      text NOT NULL DEFAULT '',
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT registry_tombstones_registry_fk
        FOREIGN KEY (registry_id, tenant_id, ecosystem)
        REFERENCES registries (id, tenant_id, ecosystem),
    CONSTRAINT registry_tombstones_version_key
        UNIQUE (registry_id, name_key, version_key)
);

CREATE INDEX registry_tombstones_tenant_idx ON registry_tombstones (tenant_id);

-- A tombstone only ever changes from removed to purged: its identity,
-- reason and creator stay as written, and a purged one never reverts.
CREATE FUNCTION registry_tombstones_guard_update() RETURNS trigger AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
        OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
        OR NEW.registry_id IS DISTINCT FROM OLD.registry_id
        OR NEW.ecosystem IS DISTINCT FROM OLD.ecosystem
        OR NEW.name_key IS DISTINCT FROM OLD.name_key
        OR NEW.version_key IS DISTINCT FROM OLD.version_key
        OR NEW.reason IS DISTINCT FROM OLD.reason
        OR NEW.created_by IS DISTINCT FROM OLD.created_by
        OR NEW.created_at IS DISTINCT FROM OLD.created_at
        OR (OLD.kind = 'purged' AND NEW.kind <> 'purged') THEN
        RAISE EXCEPTION 'registry_tombstones: only removed -> purged is allowed';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER registry_tombstones_guard_update
    BEFORE UPDATE ON registry_tombstones
    FOR EACH ROW
    EXECUTE FUNCTION registry_tombstones_guard_update();
