SET statement_timeout = 0;

-- Adds provenance:read/provenance:write, the RBAC gate for SLSA/in-toto
-- build-provenance verification status on a tenant's self-produced
-- artifacts (enterprise-only — see the SLSA attestation design).
-- Neither role_permissions wildcard grant (read_only/member/
-- security_manager's `%:read` match, admin's blanket "every permission")
-- re-fires for a permission added after 20260905232415's original bulk
-- migration, so every relevant role is granted explicitly here, same
-- convention as governance:read/sbom:read's own later siblings (e.g.
-- terraform_modules:write). provenance:read is treated like sbom:read —
-- informational, not an enforcement decision — so it is NOT excluded
-- from read_only/member the way governance:read is (decision 14 doesn't
-- apply here). On its own branch, merged before the application code
-- that checks these keys (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('provenance:read', 'View SLSA/in-toto build-provenance verification status for an artifact.'),
    ('provenance:write', 'Submit a build-provenance bundle for verification against a self-produced artifact.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('provenance:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'member', 'read_only', 'auditor', 'security_manager');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('provenance:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager');
