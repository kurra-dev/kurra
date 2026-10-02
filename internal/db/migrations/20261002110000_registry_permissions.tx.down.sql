SET statement_timeout = 0;

DELETE FROM role_permissions WHERE permission_key IN (
    'registries:admin', 'registries:hard_delete', 'npm:unpublish',
    'oci:pull', 'helm:read', 'helm:push'
);
DELETE FROM permissions WHERE key IN (
    'registries:admin', 'registries:hard_delete', 'npm:unpublish',
    'oci:pull', 'helm:read', 'helm:push'
);
