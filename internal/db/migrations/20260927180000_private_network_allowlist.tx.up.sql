SET statement_timeout = 0;

-- Backs enterprise/netallowlist — an organization-configured exception
-- to internal/netguard's default private-network SSRF block. See
-- the private network allowlist design.
--
-- organization_id gets a real FK (unlike enterprise/upstreamaccess's two
-- tables, which key on upstream_id alone because they can't FK two
-- different upstream tables — see that package's own migration) since
-- this resource only ever belongs to exactly one kind of parent.
-- ON DELETE CASCADE: an allowlist entry has no meaning once its
-- organization is gone.
CREATE TABLE private_network_allowlist_entries (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    prefix          text NOT NULL,
    description     text NOT NULL DEFAULT '',
    created_by      uuid NOT NULL REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, prefix)
);

CREATE INDEX idx_private_network_allowlist_entries_org ON private_network_allowlist_entries (organization_id);
