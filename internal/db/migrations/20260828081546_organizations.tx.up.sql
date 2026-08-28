-- Organization is the new top-level entity: the payable entity, whose
-- settings override its tenants' own settings. tenants.organization_id is
-- NOT NULL with no backfill step — there's no real deployed data at this
-- stage of the project. See the architecture doc.

CREATE TABLE organizations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    slug        text NOT NULL UNIQUE,
    max_tenants int NOT NULL DEFAULT 1,
    settings    jsonb NOT NULL DEFAULT '{}',
    created_at  timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE tenants
    ADD COLUMN organization_id uuid REFERENCES organizations(id) ON DELETE CASCADE,
    ADD COLUMN max_upstreams   int NOT NULL DEFAULT 1,
    ADD COLUMN settings        jsonb NOT NULL DEFAULT '{}';

-- Added nullable above (existing tenants have no organization to backfill
-- from), then made NOT NULL here — a single migration can't reference a
-- column it just added as NOT NULL without a value for pre-existing rows,
-- and this repo has none to worry about, so there's nothing to backfill.
ALTER TABLE tenants ALTER COLUMN organization_id SET NOT NULL;

-- Real docker/helm clients only ever address "<host>/v2/..." literally,
-- so each tenant-configured upstream gets its own full hostname, matched
-- exactly against the incoming request's Host header — see
-- internal/upstream and the architecture doc for why this replaced the
-- earlier port-per-mirror design.
CREATE TABLE oci_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    hostname      text NOT NULL UNIQUE,
    upstream_host text NOT NULL,
    ecosystem     text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_oci_upstreams_tenant ON oci_upstreams(tenant_id);
