SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key IN ('provenance:read', 'provenance:write');
DELETE FROM permissions WHERE key IN ('provenance:read', 'provenance:write');
