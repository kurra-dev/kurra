SET statement_timeout = 0;

-- member is the role for publishers and CI jobs, so it no longer holds the
-- permissions that change tenant configuration. The permission catalog rows
-- stay; admin still holds them, and custom roles may name them.

DELETE FROM role_permissions
WHERE permission_key IN (
        'bucket:write', 'credentials:write', 'upstreams:write',
        'helm_registries:write', 'helm_registries:charts:write'
    )
  AND role_id IN (SELECT id FROM roles WHERE tenant_id IS NULL AND name = 'member');
