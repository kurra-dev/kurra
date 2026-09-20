SET statement_timeout = 0;

-- Adds go_modules:write, the RBAC gate for a tenant uploading its own Go
-- module to kurra's admin API (enterprise-only — see
-- the architecture doc's "Extending kurra" and
-- the self-hosted publish design). Unlike npm:publish/maven:publish/
-- nuget:publish/cargo:publish/pypi:publish, this isn't an ecosystem
-- adapter route — GOPROXY has no public write protocol at all to mimic
-- (modules are "published" by pushing to VCS; every real private-module
-- host solves this with a bespoke admin API instead) — so it follows
-- the ordinary admin-API resource:action naming convention
-- (helm_registries:write's own shape) rather than the "<eco>:publish"
-- one. On its own branch, merged before the application code that
-- checks this key (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('go_modules:write', 'Upload a tenant''s own Go module to kurra''s admin API.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'go_modules:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'go_modules:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
