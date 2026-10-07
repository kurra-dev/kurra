SET statement_timeout = 0;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM roles WHERE tenant_id IS NOT NULL AND lower(name) IN ('member', 'read_only')) THEN
        RAISE EXCEPTION 'a custom role is named member or read_only; rename it before rolling back this migration';
    END IF;
END $$;

UPDATE roles
SET name = 'member',
    description = 'Ordinary operational write access plus ecosystem push/publish — no user, token, settings, or role management.'
WHERE tenant_id IS NULL AND name = 'publisher';

UPDATE roles
SET name = 'read_only',
    description = 'Least-privilege — metadata and pull visibility only. Default for CI/machine tokens.'
WHERE tenant_id IS NULL AND name = 'reader';

UPDATE roles
SET description = 'Read access across compliance-relevant surfaces (usage, settings, SBOM, artifacts, OCI images) without operational config access.'
WHERE tenant_id IS NULL AND name = 'auditor';

UPDATE roles
SET description = 'Manages artifact governance and SBOM policy on top of read_only''s base set.'
WHERE tenant_id IS NULL AND name = 'security_manager';

DELETE FROM api_token_permissions WHERE permission_key IN ('tokens:self', 'bucket:test');
DELETE FROM role_permissions WHERE permission_key IN ('tokens:self', 'bucket:test');
DELETE FROM permissions WHERE key IN ('tokens:self', 'bucket:test');

DELETE FROM role_permissions rp
USING roles r, permissions p
WHERE rp.role_id = r.id
  AND rp.permission_key = p.key
  AND r.tenant_id IS NULL
  AND r.name IN ('member', 'read_only', 'auditor', 'security_manager')
  AND p.scope <> 'org';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
JOIN permissions p ON
       (r.name IN ('member', 'read_only', 'auditor') AND p.verb_class = 'pull' AND p.scope = 'registry')
    OR (r.name = 'member' AND p.verb_class = 'publish' AND p.scope = 'registry')
    OR (r.name IN ('member', 'read_only', 'security_manager')
        AND p.key IN ('users:read', 'tokens:read', 'usage:read', 'settings:read', 'registries:read',
                      'credentials:read', 'artifacts:read', 'oci_images:read', 'bucket:read',
                      'sbom:read', 'tenants:read', 'provenance:read'))
    OR (r.name = 'auditor'
        AND p.key IN ('usage:read', 'settings:read', 'sbom:read', 'artifacts:read', 'oci_images:read',
                      'governance:read', 'roles:read', 'tenants:read', 'audit:read',
                      'license_policy:read', 'provenance:read'))
    OR (r.name = 'security_manager'
        AND p.key IN ('governance:read', 'governance:write', 'sbom:retry', 'provenance:write',
                      'audit:read', 'license_policy:read', 'license_policy:write',
                      'network_allowlist:write', 'workload_identity:write'))
WHERE r.tenant_id IS NULL
  AND r.name IN ('member', 'read_only', 'auditor', 'security_manager');
