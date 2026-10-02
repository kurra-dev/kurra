SET statement_timeout = 0;

-- A tenant's registries: each is a mirror of an upstream or a hosted
-- origin, never both. See internal/registries.
CREATE TABLE registries (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ecosystem   text NOT NULL CHECK (ecosystem IN (
        'npm', 'pypi', 'maven', 'nuget', 'go', 'cargo', 'rubygems', 'composer',
        'terraform', 'apt', 'rpm', 'docker', 'helm'
    )),
    kind        text NOT NULL CHECK (kind IN ('mirror', 'hosted')),
    -- path: served at /<ecosystem>/<slug>/. hostname: served at its own
    -- host. Decided at creation (internal/registries.AddressingFor).
    addressing  text NOT NULL CHECK (addressing IN ('path', 'hostname')),
    slug        text NOT NULL CHECK (slug ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    display_name text NOT NULL,
    -- Full public host; set exactly when addressing = 'hostname'.
    hostname    text,
    settings    jsonb NOT NULL DEFAULT '{}',
    -- Mirrors only.
    upstream_url text,
    -- Plain column for now: the credential table it will reference does not
    -- exist yet, so the foreign key is added when it does.
    upstream_credential_id uuid,
    state       text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'removed')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz,
    CONSTRAINT registries_kind_upstream CHECK (
        (kind = 'mirror' AND upstream_url IS NOT NULL)
        OR (kind = 'hosted' AND upstream_url IS NULL AND upstream_credential_id IS NULL)
    ),
    CONSTRAINT registries_addressing_hostname CHECK (
        (addressing = 'hostname') = (hostname IS NOT NULL)
    )
);

-- None of the unique indexes below exclude removed rows: a slug is never
-- reused, because lockfiles record the registry's URL.

-- Path-addressed: unique per tenant and ecosystem.
CREATE UNIQUE INDEX registries_path_slug_idx
    ON registries (tenant_id, ecosystem, slug) WHERE addressing = 'path';

-- Hostname-addressed: one wildcard DNS name for all tenants, so the slug
-- (and the host built from it) is unique globally.
CREATE UNIQUE INDEX registries_hostname_slug_idx
    ON registries (slug) WHERE addressing = 'hostname';
CREATE UNIQUE INDEX registries_hostname_idx
    ON registries (hostname) WHERE addressing = 'hostname';

CREATE INDEX registries_tenant_idx ON registries (tenant_id, created_at, id);

-- A trigger rather than a missing update path: it holds for any session,
-- including a future caller that forgets. Same approach as audit_events.
CREATE FUNCTION registries_reject_identity_change() RETURNS trigger AS $$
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

CREATE TRIGGER registries_identity_immutable
    BEFORE UPDATE ON registries
    FOR EACH ROW
    EXECUTE FUNCTION registries_reject_identity_change();
