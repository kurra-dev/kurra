SET statement_timeout = 0;

-- Adds apt_packages:write, the RBAC gate for uploading a .deb to a hosted apt
-- registry and for activating the tenant's signature of its Release file.
-- apt has no push protocol, so this follows the admin-API resource:action
-- naming of the other registries that are published to through the admin API.

INSERT INTO permissions (key, description) VALUES
    ('apt_packages:write', 'Upload .deb packages to a hosted apt registry and activate its signed Release files.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'apt_packages:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'member');
