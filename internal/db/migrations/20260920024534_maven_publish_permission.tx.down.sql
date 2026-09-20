SET statement_timeout = 0;

-- Reverses this migration's up side. permission_key's FK from
-- role_permissions is ON DELETE RESTRICT, so role_permissions rows must
-- go before the permissions row.

DELETE FROM role_permissions WHERE permission_key = 'maven:publish';
DELETE FROM permissions WHERE key = 'maven:publish';
