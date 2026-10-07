SET statement_timeout = 0;

-- Renames the member system role to publisher and read_only to reader, adds
-- tokens:self and bucket:test (admin only, besides tokens:self below), and
-- rewrites the tenant- and registry-scoped grants of the four non-admin
-- system roles. Their org-scoped grants are kept, except that
-- security_manager no longer manages the network allowlist or workload
-- identity trust policies.

-- A tenant's custom role shadows a system role of the same name, so refuse to
-- give a system role a name a custom role already uses.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM roles WHERE tenant_id IS NOT NULL AND lower(name) IN ('publisher', 'reader')) THEN
        RAISE EXCEPTION 'a custom role is named publisher or reader; rename it before applying this migration';
    END IF;
END $$;

UPDATE roles
SET name = 'publisher',
    description = 'Pulls from and publishes to every registry of the tenant, and creates its own personal tokens. Never deletes.'
WHERE tenant_id IS NULL AND name = 'member';

UPDATE roles
SET name = 'reader',
    description = 'Pulls from every registry of the tenant and creates its own personal tokens. The default role for a new member.'
WHERE tenant_id IS NULL AND name = 'read_only';

UPDATE roles
SET description = 'Reads every compliance-relevant surface (settings, usage, governance, audit, users, tokens, roles, credentials and bucket metadata) without pulling or changing anything.'
WHERE tenant_id IS NULL AND name = 'auditor';

UPDATE roles
SET description = 'Manages artifact governance, SBOM, provenance and license policy. Pulls nothing and cannot see users, tokens or credentials.'
WHERE tenant_id IS NULL AND name = 'security_manager';

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('tokens:self', 'Create personal API tokens for oneself.', 'write', 'tenant'),
    ('bucket:test', 'Test the tenant''s stored storage bucket credentials, which makes an outbound request.', 'action', 'tenant');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('tokens:self'), ('bucket:test')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

DELETE FROM role_permissions rp
USING roles r, permissions p
WHERE rp.role_id = r.id
  AND rp.permission_key = p.key
  AND r.tenant_id IS NULL
  AND r.name IN ('publisher', 'reader', 'auditor', 'security_manager')
  AND (p.scope <> 'org'
       OR (r.name = 'security_manager' AND p.key IN ('network_allowlist:write', 'workload_identity:write')));

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
JOIN permissions p ON
       p.key IN ('registries:read', 'artifacts:read', 'oci_images:read', 'sbom:read', 'provenance:read', 'tenants:read')
    OR (r.name IN ('publisher', 'reader')
        AND ((p.verb_class = 'pull' AND p.scope = 'registry') OR p.key = 'tokens:self'))
    OR (r.name = 'publisher' AND p.verb_class = 'publish' AND p.scope = 'registry')
    OR (r.name IN ('auditor', 'security_manager')
        AND p.key IN ('settings:read', 'usage:read', 'governance:read', 'license_policy:read', 'audit:read'))
    OR (r.name = 'auditor'
        AND p.key IN ('users:read', 'tokens:read', 'roles:read', 'credentials:read', 'bucket:read'))
    OR (r.name = 'security_manager'
        AND p.key IN ('governance:write', 'sbom:retry', 'provenance:write', 'license_policy:write'))
WHERE r.tenant_id IS NULL
  AND r.name IN ('publisher', 'reader', 'auditor', 'security_manager');
