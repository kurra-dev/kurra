SET statement_timeout = 0;

-- Adds composer_packages:write, the RBAC gate for a tenant uploading its
-- own published Composer package to kurra's admin API (enterprise-only
-- — see the architecture doc's "Extending kurra" and
-- the Composer ecosystem design). Same "no public write protocol to
-- mimic" reasoning as go_modules:write/terraform_modules:write — a
-- private Composer repo is just a document Satis/private Packagist
-- regenerates from stored packages, not something a client pushes to —
-- so this follows the ordinary admin-API resource:action naming
-- convention rather than the "<eco>:publish" one. On its own branch,
-- merged before the application code that checks this key (CLAUDE.md's
-- migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('composer_packages:write', 'Upload a tenant''s own published Composer package to kurra''s admin API.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'composer_packages:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'composer_packages:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
