-- helm_registries:write was never granted to member, so it is not restored.
INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES
    ('upstreams:write'), ('credentials:write'), ('bucket:write'),
    ('helm_registries:charts:write')
) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'member'
ON CONFLICT DO NOTHING;
