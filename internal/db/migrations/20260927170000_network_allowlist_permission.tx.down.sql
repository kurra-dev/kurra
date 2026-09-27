SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key IN ('network_allowlist:read', 'network_allowlist:write');
DELETE FROM permissions WHERE key IN ('network_allowlist:read', 'network_allowlist:write');
