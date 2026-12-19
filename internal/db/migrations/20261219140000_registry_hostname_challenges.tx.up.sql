SET statement_timeout = 0;

-- The token a tenant puts in DNS to show it is the one claiming a custom
-- hostname. Made when first asked for; it never changes, so the record can be
-- created before the registry is.
CREATE TABLE registry_hostname_challenges (
    tenant_id  uuid PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    token      text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);
