SET statement_timeout = 0;

-- Adds apk_packages:write, the RBAC gate for uploading an .apk to a hosted apk
-- registry and for activating the tenant's signature of its APKINDEX.

INSERT INTO permissions (key, description) VALUES
    ('apk_packages:write', 'Upload .apk packages to a hosted apk registry and activate its signed APKINDEX.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'apk_packages:write'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'member');
