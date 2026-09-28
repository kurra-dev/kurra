SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key IN ('workload_identity:read', 'workload_identity:write');
DELETE FROM permissions WHERE key IN ('workload_identity:read', 'workload_identity:write');
