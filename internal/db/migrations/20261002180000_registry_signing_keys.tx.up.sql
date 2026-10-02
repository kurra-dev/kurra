SET statement_timeout = 0;

-- Lets signing keys reference a registry together with its tenant, so a key
-- can never disagree with its registry about who owns it.
ALTER TABLE registries
    ADD CONSTRAINT registries_id_tenant_key UNIQUE (id, tenant_id);

-- Public keys a tenant registers on a hosted registry. kurra verifies
-- signatures against them and never holds private keys, so only the
-- armored public key is stored. A revoked key stays as a record.
CREATE TABLE registry_signing_keys (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id       uuid NOT NULL,
    key_type          text NOT NULL CHECK (key_type = 'openpgp'),
    label             text NOT NULL DEFAULT '',
    public_key        text NOT NULL CHECK (public_key <> ''),
    fingerprint       text NOT NULL CHECK (fingerprint ~ '^([0-9A-F]{40}|[0-9A-F]{64})$'),
    key_id            text NOT NULL CHECK (key_id ~ '^[0-9A-F]{16}$'),
    algorithm         text NOT NULL,
    bits              integer NOT NULL CHECK (bits > 0),
    created_at_key    timestamptz NOT NULL,
    expires_at_key    timestamptz,
    added_by          text NOT NULL DEFAULT '',
    added_at          timestamptz NOT NULL DEFAULT now(),
    revoked_at        timestamptz,
    CONSTRAINT registry_signing_keys_registry_fk
        FOREIGN KEY (registry_id, tenant_id)
        REFERENCES registries (id, tenant_id) ON DELETE CASCADE,
    CONSTRAINT registry_signing_keys_fingerprint_key
        UNIQUE (registry_id, fingerprint)
);

CREATE INDEX registry_signing_keys_registry_idx
    ON registry_signing_keys (registry_id, added_at, id);
