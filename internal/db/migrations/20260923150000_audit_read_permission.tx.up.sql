SET statement_timeout = 0;

-- Adds audit:read, the RBAC gate for internal/api/audit_events.go's
-- read/list API in front of audit_events (see
-- 20260923120000_audit_events_table, the durable-persistence-only pass
-- this follows). Deliberately restrictive, mirroring governance:read's
-- posture (20260905232415_rbac_permissions_roles' decision 14) rather
-- than provenance:read's broad one (20260920050000_slsa_provenance_
-- permission): a tenant's audit trail is exactly the kind of compliance-
-- sensitive surface decision 14 carves out for the auditor persona
-- specifically, not something read_only/member should gain just because
-- the key happens to end in `:read`. Neither role_permissions wildcard
-- grant (read_only/member's `%:read` match, admin's blanket "every
-- permission") re-fires for a permission added after that original bulk
-- migration, so every relevant role is granted explicitly here, same
-- convention as governance:read/sbom:read's own later siblings. On its
-- own branch, merged before the application code that checks this key
-- (CLAUDE.md's migration-isolation rule).

INSERT INTO permissions (key, description) VALUES
    ('audit:read', 'List a tenant''s durable audit trail (audit_events).');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('audit:read')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name IN ('admin', 'security_manager', 'auditor');
