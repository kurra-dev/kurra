SET statement_timeout = 0;

-- Manual blocks and governance exceptions, and the release and first-seen
-- times the minimum release age is measured from. IF NOT EXISTS: a database
-- that ran these as enterprise migrations already holds both tables in this
-- shape.

CREATE TABLE IF NOT EXISTS artifact_governance_overrides (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid (),
    tenant_id uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    ecosystem text NOT NULL,
    name text NOT NULL,
    version text,
    decision text NOT NULL
        CONSTRAINT artifact_governance_overrides_decision_check CHECK (decision IN ('block', 'allow')),
    reason text NOT NULL DEFAULT '',
    set_by uuid REFERENCES users (id) ON DELETE SET NULL,
    set_at timestamptz NOT NULL DEFAULT now(),
    scope text NOT NULL DEFAULT 'all'
        CONSTRAINT artifact_governance_overrides_scope_check
        CHECK (scope IN ('all', 'advisory', 'license', 'min_age', 'reputation', 'signature', 'attestation')),
    accepted_advisory_ids jsonb NOT NULL DEFAULT '[]',
    expires_at timestamptz,
    CONSTRAINT artifact_governance_overrides_scope_allow_only
        CHECK (scope = 'all' OR decision = 'allow'),
    CONSTRAINT artifact_governance_overrides_accepted_ids_advisory_only
        CHECK (jsonb_array_length(accepted_advisory_ids) = 0 OR scope = 'advisory')
);

CREATE UNIQUE INDEX IF NOT EXISTS artifact_governance_overrides_key_idx
    ON artifact_governance_overrides (tenant_id, ecosystem, name, COALESCE(version, ''));

-- A block on one letter case of a Go module also applies to the others.
CREATE INDEX IF NOT EXISTS artifact_governance_overrides_lower_name_idx
    ON artifact_governance_overrides (tenant_id, ecosystem, lower(name));

CREATE TABLE IF NOT EXISTS minage_release_times (
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    registry_id   text        NOT NULL DEFAULT '',
    ecosystem     text        NOT NULL,
    name          text        NOT NULL,
    version       text        NOT NULL,
    released_at   timestamptz NOT NULL,
    observed_at   timestamptz NOT NULL DEFAULT now(),
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, registry_id, ecosystem, name, version)
);
