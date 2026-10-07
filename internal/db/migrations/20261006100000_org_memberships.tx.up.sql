SET statement_timeout = 0;

-- Organization memberships: one row per (user, organization), the only
-- thing that grants an org-level action. An older enterprise migration
-- (20260901090000_org_memberships) creates the same table; migrations from
-- every set run in one pass and a set enabled later runs its older
-- migrations last, so both use IF NOT EXISTS and either may come first.
CREATE TABLE IF NOT EXISTS org_memberships (
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    role            text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, organization_id)
);
CREATE INDEX IF NOT EXISTS idx_org_memberships_org ON org_memberships(organization_id);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'org_memberships_role_check'
          AND conrelid = 'org_memberships'::regclass
    ) THEN
        ALTER TABLE org_memberships
            ADD CONSTRAINT org_memberships_role_check CHECK (role IN ('owner', 'auditor', 'viewer'));
    END IF;
END $$;

-- Every organization needs an owner. For each live organization that has
-- none, every user holding the system admin role in one of its live
-- tenants becomes one, so existing databases stay administrable. A user
-- who already has a lower org role keeps it.
INSERT INTO org_memberships (user_id, organization_id, role)
SELECT DISTINCT m.user_id, t.organization_id, 'owner'
FROM memberships m
JOIN tenants t ON t.id = m.tenant_id AND t.deleted_at IS NULL
JOIN organizations o ON o.id = t.organization_id AND o.deleted_at IS NULL
JOIN roles r ON r.id = m.role_id AND r.tenant_id IS NULL AND r.name = 'admin'
JOIN users u ON u.id = m.user_id AND u.organization_id = t.organization_id
WHERE NOT EXISTS (
    SELECT 1 FROM org_memberships om
    WHERE om.organization_id = t.organization_id AND om.role = 'owner'
)
ON CONFLICT (user_id, organization_id) DO NOTHING;
