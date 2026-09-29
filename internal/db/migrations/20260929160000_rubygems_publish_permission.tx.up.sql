SET statement_timeout = 0;

-- Adds rubygems:publish, the RBAC gate for a tenant pushing/yanking its
-- own RubyGems gems (enterprise-only — see the architecture doc's
-- "Extending kurra"). Same "<eco>:publish" shape as cargo:publish: `gem
-- push` is a real client-initiated write protocol, unlike composer/rpm.
INSERT INTO permissions (key, description) VALUES
    ('rubygems:publish', 'Push, yank, or unyank a tenant''s own RubyGems gem.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'rubygems:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'rubygems:publish'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'member';
