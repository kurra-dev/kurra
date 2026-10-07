SET statement_timeout = 0;

-- Artifacts a gate refused for a tenant. A refused pull never reaches
-- cached_artifacts (nothing is fetched), so this is the only record of what
-- was blocked or quarantined and why. One row per artifact file and gate;
-- repeat refusals update it.
CREATE TABLE blocked_artifacts (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ecosystem        text NOT NULL,
    name             text NOT NULL,
    version          text NOT NULL DEFAULT '',
    path             text NOT NULL DEFAULT '',
    gate             text NOT NULL CHECK (gate IN ('governance', 'advisory', 'advisory_unavailable', 'license', 'reputation', 'min_age')),
    decision         text NOT NULL CHECK (decision IN ('quarantine', 'block')),
    reasons          jsonb NOT NULL DEFAULT '[]',
    reference_ids    jsonb NOT NULL DEFAULT '[]',
    first_blocked_at timestamptz NOT NULL DEFAULT now(),
    last_blocked_at  timestamptz NOT NULL DEFAULT now(),
    block_count      bigint NOT NULL DEFAULT 1 CHECK (block_count > 0),
    status           text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'resolved', 'excepted')),
    resolved_at      timestamptz
);

CREATE UNIQUE INDEX blocked_artifacts_identity_key
    ON blocked_artifacts (tenant_id, ecosystem, name, version, path, gate);

CREATE INDEX blocked_artifacts_tenant_recent_idx
    ON blocked_artifacts (tenant_id, last_blocked_at DESC, id DESC);
