SET statement_timeout = 0;

-- Granted to the system roles that hold every other pull permission, by
-- following oci:pull rather than naming them. Custom roles are not granted
-- it: a role that should pull names the permission explicitly. Homebrew
-- registries can only be mirrors, so there is no homebrew:publish or
-- homebrew:delete.
INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('homebrew:pull', 'Pull bottles from a Homebrew registry.', 'pull', 'registry');

INSERT INTO role_permissions (role_id, permission_key)
SELECT rp.role_id, 'homebrew:pull'
FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
WHERE rp.permission_key = 'oci:pull' AND r.tenant_id IS NULL;
