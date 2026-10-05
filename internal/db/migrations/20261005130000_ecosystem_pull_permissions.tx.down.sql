DELETE FROM role_permissions WHERE permission_key IN (
    'npm:pull', 'pypi:pull', 'maven:pull', 'nuget:pull', 'go:pull', 'cargo:pull',
    'rubygems:pull', 'composer:pull', 'terraform:pull', 'apt:pull', 'rpm:pull', 'apk:pull'
);
DELETE FROM permissions WHERE key IN (
    'npm:pull', 'pypi:pull', 'maven:pull', 'nuget:pull', 'go:pull', 'cargo:pull',
    'rubygems:pull', 'composer:pull', 'terraform:pull', 'apt:pull', 'rpm:pull', 'apk:pull'
);
