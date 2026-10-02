SET statement_timeout = 0;

-- Standalone, encrypted upstream credentials that many mirror registries
-- can reference. Separate from upstream_credentials, which holds the
-- per-ecosystem credential the existing fetch path uses. secret_ciphertext
-- is AES-256-GCM (internal/credential's Seal/Open); the secret is never
-- selected for list/get, only by the resolve path.
CREATE TABLE registry_credentials (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name              text NOT NULL CHECK (name <> ''),
    description       text NOT NULL DEFAULT '',
    scheme            text NOT NULL CHECK (scheme IN ('basic', 'bearer', 'raw')),
    username          text NOT NULL DEFAULT '',
    secret_ciphertext bytea NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    deleted_at        timestamptz,
    -- Target of registries' composite foreign key.
    CONSTRAINT registry_credentials_tenant_id_key UNIQUE (tenant_id, id)
);

-- A deleted credential frees its name.
CREATE UNIQUE INDEX registry_credentials_name_idx
    ON registry_credentials (tenant_id, name) WHERE deleted_at IS NULL;

CREATE INDEX registry_credentials_list_idx
    ON registry_credentials (tenant_id, created_at, id) WHERE deleted_at IS NULL;

-- A registry may only reference a credential of its own tenant. NO ACTION
-- (not RESTRICT) so deleting a tenant can cascade through both tables.
ALTER TABLE registries
    ADD CONSTRAINT registries_upstream_credential_fk
    FOREIGN KEY (tenant_id, upstream_credential_id)
    REFERENCES registry_credentials (tenant_id, id);

-- Credentials are soft deleted, so the foreign key alone would still accept
-- a reference to a deleted one. The share lock makes this check serialise
-- with the credential delete, which locks the row first.
CREATE FUNCTION registries_require_live_credential() RETURNS trigger AS $$
BEGIN
    IF NEW.upstream_credential_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.upstream_credential_id IS NOT DISTINCT FROM OLD.upstream_credential_id THEN
        RETURN NEW;
    END IF;
    PERFORM 1 FROM registry_credentials
        WHERE id = NEW.upstream_credential_id
          AND tenant_id = NEW.tenant_id
          AND deleted_at IS NULL
        FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'registries: upstream credential does not exist'
            USING ERRCODE = 'foreign_key_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER registries_live_credential
    BEFORE INSERT OR UPDATE OF upstream_credential_id ON registries
    FOR EACH ROW
    EXECUTE FUNCTION registries_require_live_credential();
