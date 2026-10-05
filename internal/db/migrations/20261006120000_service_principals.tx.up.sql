SET statement_timeout = 0;

-- Service principals: tenant-owned machine identities. role_id is the ceiling
-- every token of the principal is bounded by at each request. A deleted
-- principal keeps its row (deleted_at) so audit records still resolve, and
-- frees its name for reuse.
CREATE TABLE service_principals (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name        text NOT NULL CHECK (btrim(name) <> ''),
    description text NOT NULL DEFAULT '',
    role_id     uuid NOT NULL REFERENCES roles(id),
    created_by  uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    disabled_at timestamptz,
    deleted_at  timestamptz,
    CONSTRAINT service_principals_id_tenant_key UNIQUE (id, tenant_id)
);

CREATE UNIQUE INDEX service_principals_tenant_name_key
    ON service_principals (tenant_id, lower(name))
    WHERE deleted_at IS NULL;

-- A token belongs to a user (created_by) or to a service principal of the
-- same tenant, never both.
ALTER TABLE api_tokens
    ADD COLUMN service_principal_id uuid,
    ADD CONSTRAINT api_tokens_service_principal_fkey
        FOREIGN KEY (service_principal_id, tenant_id)
        REFERENCES service_principals (id, tenant_id) ON DELETE CASCADE,
    ADD CONSTRAINT api_tokens_single_owner
        CHECK (service_principal_id IS NULL OR created_by IS NULL);

CREATE INDEX api_tokens_service_principal_idx
    ON api_tokens (service_principal_id)
    WHERE service_principal_id IS NOT NULL;

INSERT INTO permissions (key, description, verb_class, scope) VALUES
    ('service_principals:read', 'List and view the tenant''s service principals and their tokens.', 'read', 'tenant'),
    ('service_principals:write', 'Create, change, disable and delete service principals, and mint and revoke their tokens.', 'write', 'tenant');

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, p.key
FROM roles r
CROSS JOIN (VALUES ('service_principals:read'), ('service_principals:write')) AS p(key)
WHERE r.tenant_id IS NULL AND r.name = 'admin';

INSERT INTO role_permissions (role_id, permission_key)
SELECT r.id, 'service_principals:read'
FROM roles r
WHERE r.tenant_id IS NULL AND r.name = 'auditor';
