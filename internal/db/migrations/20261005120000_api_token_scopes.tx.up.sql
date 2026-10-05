SET statement_timeout = 0;

-- A token's own permission subset. Effective access is this set
-- intersected with the owner's live permissions, so a token can never
-- exceed its owner. Explicit keys, so a permission added to the catalogue
-- later never widens an existing token.
ALTER TABLE api_tokens
    ADD CONSTRAINT api_tokens_id_tenant_key UNIQUE (id, tenant_id);

CREATE TABLE api_token_permissions (
    token_id       uuid NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
    permission_key text NOT NULL REFERENCES permissions(key) ON DELETE RESTRICT,
    PRIMARY KEY (token_id, permission_key)
);

-- 'selected' restricts the token to api_token_registries; 'all' reaches every
-- registry of the tenant, including ones created later. The API turns "no
-- registries chosen" into 'all'; a 'selected' token with no rows reaches
-- nothing, never everything.
ALTER TABLE api_tokens
    ADD COLUMN registry_scope text NOT NULL DEFAULT 'all'
        CHECK (registry_scope IN ('all', 'selected'));

CREATE TABLE api_token_registries (
    token_id    uuid NOT NULL,
    tenant_id   uuid NOT NULL,
    registry_id uuid NOT NULL,
    PRIMARY KEY (token_id, registry_id),
    FOREIGN KEY (token_id, tenant_id) REFERENCES api_tokens (id, tenant_id) ON DELETE CASCADE,
    FOREIGN KEY (registry_id, tenant_id) REFERENCES registries (id, tenant_id) ON DELETE CASCADE
);

CREATE INDEX api_token_registries_registry_idx ON api_token_registries (registry_id);

-- Tokens minted before scoping keep what their role grants today, as a
-- snapshot.
INSERT INTO api_token_permissions (token_id, permission_key)
SELECT t.id, rp.permission_key
FROM api_tokens t
JOIN role_permissions rp ON rp.role_id = t.role_id;
