SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key IN ('license_policy:read', 'license_policy:write');
DELETE FROM permissions WHERE key IN ('license_policy:read', 'license_policy:write');
