SET statement_timeout = 0;

-- Restores tokens:read with the grants the built-in roles had. Grants of it to
-- custom roles and tokens were deleted on the way up and are not restored.

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('tokens:read', 'List a tenant''s API tokens.', 'read', 'tenant');

INSERT INTO role_permissions (role_id, permission_key)
SELECT id, 'tokens:read'
FROM roles
WHERE tenant_id IS NULL AND name IN ('admin', 'auditor');
