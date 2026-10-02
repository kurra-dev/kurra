SET statement_timeout = 0;

-- Strict mode: a hosted registry accepts only publishes whose name one of
-- its reservations covers. On by default; NULL for mirrors, which have no
-- publishes.
ALTER TABLE registries ADD COLUMN strict_mode boolean;
UPDATE registries SET strict_mode = true WHERE kind = 'hosted';
ALTER TABLE registries ADD CONSTRAINT registries_strict_mode_kind CHECK (
    (kind = 'hosted') = (strict_mode IS NOT NULL)
);

-- Lets reservations reference a registry together with its tenant and
-- ecosystem, so a reservation can never disagree with its registry.
ALTER TABLE registries
    ADD CONSTRAINT registries_id_tenant_ecosystem_key UNIQUE (id, tenant_id, ecosystem);

-- Names a hosted registry reserves. Reservations are unique across an
-- organisation (all of its tenants): no two may overlap. Equal normalised
-- patterns are stopped by the unique constraint; overlap between different
-- patterns (a scope and a name inside it, a prefix and a longer one) is
-- checked by the store under a per-organisation, per-ecosystem advisory
-- lock, because the rules are per ecosystem and not expressible as an index.
CREATE TABLE registry_reserved_names (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    registry_id        uuid NOT NULL,
    tenant_id          uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    organization_id    uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    ecosystem          text NOT NULL,
    pattern            text NOT NULL CHECK (pattern <> ''),
    pattern_normalized text NOT NULL CHECK (pattern_normalized <> ''),
    created_by         text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT registry_reserved_names_registry_fk
        FOREIGN KEY (registry_id, tenant_id, ecosystem)
        REFERENCES registries (id, tenant_id, ecosystem) ON DELETE CASCADE,
    CONSTRAINT registry_reserved_names_org_pattern_key
        UNIQUE (organization_id, ecosystem, pattern_normalized)
);

CREATE INDEX registry_reserved_names_registry_idx
    ON registry_reserved_names (registry_id, created_at, id);
CREATE INDEX registry_reserved_names_tenant_idx
    ON registry_reserved_names (tenant_id, ecosystem);
