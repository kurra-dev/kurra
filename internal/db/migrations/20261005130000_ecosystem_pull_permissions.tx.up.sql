SET statement_timeout = 0;

-- A pull permission for every ecosystem that had none, so a token can be
-- limited to what it may download. Granted to the roles that hold oci:pull
-- (admin, member, read_only, auditor); security_manager holds none, as with
-- oci:pull. Custom roles are not granted any: a role that should pull
-- names the permission explicitly.

INSERT INTO permissions (key, description) VALUES
    ('npm:pull', 'Pull packages from an npm registry.'),
    ('pypi:pull', 'Pull packages from a PyPI registry.'),
    ('maven:pull', 'Pull artifacts from a Maven registry.'),
    ('nuget:pull', 'Pull packages from a NuGet registry.'),
    ('go:pull', 'Pull modules from a Go module registry.'),
    ('cargo:pull', 'Pull crates from a Cargo registry.'),
    ('rubygems:pull', 'Pull gems from a RubyGems registry.'),
    ('composer:pull', 'Pull packages from a Composer registry.'),
    ('terraform:pull', 'Pull modules and providers from a Terraform registry.'),
    ('apt:pull', 'Pull packages from an APT registry.'),
    ('rpm:pull', 'Pull packages from an RPM registry.'),
    ('apk:pull', 'Pull packages from an APK registry.');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('npm:pull'), ('pypi:pull'), ('maven:pull'), ('nuget:pull'), ('go:pull'),
    ('cargo:pull'), ('rubygems:pull'), ('composer:pull'), ('terraform:pull'),
    ('apt:pull'), ('rpm:pull'), ('apk:pull')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'member', 'read_only', 'auditor');
