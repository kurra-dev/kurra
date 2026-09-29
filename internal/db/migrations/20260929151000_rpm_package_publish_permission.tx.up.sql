SET statement_timeout = 0;

-- Adds rpm_packages:write, the RBAC gate for a tenant uploading its own
-- published RPM package to kurra's admin API (enterprise-only — see
-- the architecture doc's "Extending kurra" and
-- the RPM ecosystem design). Same "no public write protocol to
-- mimic" reasoning as composer_packages:write/go_modules:write — yum/dnf
-- has no client-initiated push at all — so this follows the ordinary
-- admin-API resource:action naming convention rather than the
-- "<eco>:publish" one. On its own branch, merged before the application
-- code that checks this key (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('rpm_packages:write', 'Upload a tenant''s own published RPM package to kurra''s admin API.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'rpm_packages:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'rpm_packages:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
