SET statement_timeout = 0;

-- Adds terraform_modules:write, the RBAC gate for a tenant uploading its
-- own Terraform module to kurra's admin API (enterprise-only — see
-- the architecture doc's "Extending kurra" and
-- the self-hosted publish design). Same "Group B" shape as
-- go_modules:write: the module registry protocol has no public write
-- API to mimic (Terraform Cloud's own module publish is a proprietary
-- VCS-webhook flow, not something the terraform CLI itself pushes to),
-- so this follows the ordinary admin-API resource:action naming
-- convention rather than the "<eco>:publish" one. On its own branch,
-- merged before the application code that checks this key (CLAUDE.md's
-- migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('terraform_modules:write', 'Upload a tenant''s own Terraform module to kurra''s admin API.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'terraform_modules:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'terraform_modules:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
