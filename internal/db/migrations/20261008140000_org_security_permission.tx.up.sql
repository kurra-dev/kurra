SET statement_timeout = 0;

-- Organization-wide security views. Org-scoped, so only an organization role
-- grants it: owner and auditor.
INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('org_security:read', 'View security posture across the organization''s tenants, such as blocked packages.', 'read', 'org');
