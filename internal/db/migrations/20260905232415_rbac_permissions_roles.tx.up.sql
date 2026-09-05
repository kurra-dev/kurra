-- RBAC redesign, Phase 1 — see the RBAC model review.
-- Fine-grained permissions bundled into roles (system, seeded here; custom
-- tenant roles are Phase 4, not yet creatable via any API). memberships/
-- api_tokens gain a nullable role_id alongside their existing `role`
-- enum column — both are read going forward until Phase 3's cutover
-- drops the enum column entirely.

CREATE TABLE permissions (
    key         text PRIMARY KEY,
    description text NOT NULL
);

CREATE TABLE roles (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid REFERENCES tenants(id) ON DELETE CASCADE,  -- NULL = system role
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    is_system   boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- System roles unique by name globally; a tenant's custom roles (Phase 4)
-- unique within that tenant — same COALESCE-on-nullable-column pattern as
-- usage_daily_counters/artifact_governance_overrides.
CREATE UNIQUE INDEX roles_name_key
    ON roles (COALESCE(tenant_id, '00000000-0000-0000-0000-000000000000'::uuid), name);

CREATE TABLE role_permissions (
    role_id        uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_key text NOT NULL REFERENCES permissions(key) ON DELETE RESTRICT,
    PRIMARY KEY (role_id, permission_key)
);

-- One role per principal (decision 7 in 1.4) — no multi-role join table.
-- FK stays the Postgres default (RESTRICT): deleting a role still held by
-- someone must fail loudly (see decision 8) — not applicable to system
-- roles yet, since they're never deleted, but the constraint is shared
-- infrastructure with Phase 4's custom roles.
ALTER TABLE memberships ADD COLUMN role_id uuid REFERENCES roles(id);
ALTER TABLE api_tokens  ADD COLUMN role_id uuid REFERENCES roles(id);

-- membership_role predates `auditor` and, due to a historical bug (see
-- the security manager enum fix, superseded by this
-- document), was never actually extended for `security_manager` either —
-- every existing CreateToken/AddMembership call still writes this enum
-- column (dropped only in Phase 3's cutover), so both values must become
-- valid here or assigning either role through today's write path keeps
-- failing at the database, the exact bug class this redesign exists to
-- close. Additive only — safe to run in the same transaction as long as
-- neither new value is used by a write in this same transaction (it
-- isn't; the backfill below only reads existing values).
ALTER TYPE membership_role ADD VALUE IF NOT EXISTS 'security_manager';
ALTER TYPE membership_role ADD VALUE IF NOT EXISTS 'auditor';

-- Permission catalog — verbatim from 1.4's audited list. Grouped by
-- resource; verb suffix matches the actual gate found in code today.
INSERT INTO permissions (key, description) VALUES
    -- Core (OSS)
    ('users:read', 'List a tenant''s users and their roles.'),
    ('users:write', 'Create a tenant user or change their role.'),
    ('sessions:revoke', 'Force-logout a user''s active sessions.'),
    ('tokens:read', 'List a tenant''s API tokens.'),
    ('tokens:write', 'Create or revoke an API token.'),
    ('usage:read', 'View a tenant''s usage metering data.'),
    ('settings:read', 'View a tenant''s effective settings.'),
    ('settings:write', 'Change a tenant''s settings overrides.'),
    ('upstreams:read', 'List a tenant''s configured upstreams.'),
    ('upstreams:write', 'Create or delete a tenant''s configured upstreams.'),
    ('credentials:read', 'List a tenant''s upstream credentials.'),
    ('credentials:write', 'Create or delete a tenant''s upstream credentials.'),
    ('artifacts:read', 'List, look up, or download cached artifacts.'),
    ('oci_images:read', 'View OCI image tags, manifests, history, and chart metadata.'),
    ('bucket:read', 'View a tenant''s configured storage bucket.'),
    ('bucket:write', 'Configure or remove a tenant''s storage bucket.'),
    ('org_tenants:write', 'Create a tenant within an organization.'),
    ('org_settings:read', 'View an organization''s settings.'),
    ('org_settings:write', 'Change an organization''s settings.'),
    ('entitlements:read', 'View an organization''s license entitlements.'),
    ('oci:push', 'Push an OCI image or Helm chart to a mirrored upstream.'),
    ('npm:publish', 'Publish, deprecate, or unpublish a tenant''s own npm package.'),
    -- Enterprise
    ('governance:read', 'List or get artifact governance overrides (block/quarantine).'),
    ('governance:write', 'Create or delete artifact governance overrides (block/quarantine).'),
    ('sbom:read', 'View or download an artifact''s SBOM/scan status.'),
    ('sbom:retry', 'Retry a failed SBOM generation or scan.'),
    ('helm_registries:read', 'List a tenant''s virtual Helm registries and charts.'),
    ('helm_registries:write', 'Create or delete a tenant''s virtual Helm registry.'),
    ('helm_registries:charts:write', 'Upload a chart to a tenant''s virtual Helm registry.'),
    ('org_memberships:write', 'Add or remove an organization-level membership.'),
    ('sso_connections:write', 'Configure an organization''s SSO connection.'),
    ('upstream_access:write', 'Configure per-upstream IP/token access restrictions.');

-- Built-in (system) roles — tenant_id NULL, is_system true, immutable
-- (decision 12): never editable via the admin API at any license tier.
INSERT INTO roles (name, description, is_system) VALUES
    ('admin', 'Full access to every tenant-scoped permission.', true),
    ('member', 'Ordinary operational write access plus ecosystem push/publish — no user, token, settings, or role management.', true),
    ('read_only', 'Least-privilege — metadata and pull visibility only. Default for CI/machine tokens.', true),
    ('auditor', 'Read access across compliance-relevant surfaces (usage, settings, SBOM, artifacts, OCI images) without operational config access.', true),
    ('security_manager', 'Manages artifact governance and SBOM policy on top of read_only''s base set.', true);

-- admin: every permission.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r, permissions p
WHERE r.tenant_id IS NULL AND r.name = 'admin';

-- read_only: every `*:read`-suffixed permission (the fetch-path read
-- equivalents — artifacts:read/oci_images:read — are already included by
-- this suffix match), except governance:read (decision 14) — read_only
-- stays "metadata/pull visibility only" and must not gain compliance
-- visibility just because governance's permission happens to end in
-- `:read`; that visibility is what the auditor role exists for.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r, permissions p
WHERE r.tenant_id IS NULL AND r.name = 'read_only' AND p.key LIKE '%:read' AND p.key NOT LIKE 'governance:%';

-- member: read_only's set, plus ecosystem push/publish and ordinary
-- write actions on upstreams/credentials/bucket — explicitly NOT
-- users/tokens/settings/roles. helm_registries:charts:write is included
-- too: 1.4's audited catalog notes chart upload is gated RoleMember
-- today, so member must keep that ability once the route moves to a
-- permission check (see the RBAC model review and this
-- migration's sibling application-code commit for the full reasoning).
-- governance:read is excluded from the wildcard for the same reason as
-- read_only above (decision 14) — member is an operational write role,
-- not a compliance-visibility one.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r, permissions p
WHERE r.tenant_id IS NULL AND r.name = 'member' AND p.key LIKE '%:read' AND p.key NOT LIKE 'governance:%';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('oci:push'), ('npm:publish'),
    ('upstreams:write'), ('credentials:write'), ('bucket:write'),
    ('helm_registries:charts:write')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'member';

-- auditor: read-only across compliance-relevant surfaces, including
-- governance:read (decision 14) — this is the whole point of the
-- auditor role: compliance visibility without override-writing power.
-- governance:write is deliberately not granted here; an auditor reviews,
-- doesn't act.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('usage:read'), ('settings:read'), ('sbom:read'),
    ('artifacts:read'), ('oci_images:read'), ('governance:read')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'auditor';

-- security_manager: read_only's base set, plus governance and SBOM
-- policy actions. sbom:read and, since decision 14, governance:read are
-- already included via the wildcard join below (both are `*:read`-
-- suffixed) — only the write-level actions need adding explicitly.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r, permissions p
WHERE r.tenant_id IS NULL AND r.name = 'security_manager' AND p.key LIKE '%:read';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('governance:write'), ('sbom:retry')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'security_manager';

-- Backfill role_id for every existing membership/token row from its
-- current `role` enum value — a straightforward 1:1 mapping onto the
-- system role of the same name. Any security_manager row that slipped
-- through despite the historical bug maps to the new security_manager
-- system role too.
UPDATE memberships m
SET role_id = r.id
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = m.role::text;

UPDATE api_tokens t
SET role_id = r.id
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = t.role::text;
