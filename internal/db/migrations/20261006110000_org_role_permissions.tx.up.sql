SET statement_timeout = 0;

-- Org-scoped permissions now come only from an organization membership's
-- role, whose bundles are fixed in code. Adds the org-scoped reads the
-- auditor and owner roles need, and removes every org-scoped grant from
-- tenant roles (system and custom) and from API tokens.

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('org_memberships:read', 'List the organization''s memberships and their roles.', 'read', 'org'),
    ('sso_connections:read', 'List the organization''s SSO connections.', 'read', 'org'),
    ('org_audit:read', 'Read and export the organization''s audit trail and activity feed.', 'read', 'org');

DELETE FROM api_token_permissions
WHERE permission_key IN (SELECT key FROM permissions WHERE scope = 'org');

DELETE FROM role_permissions
WHERE permission_key IN (SELECT key FROM permissions WHERE scope = 'org');
