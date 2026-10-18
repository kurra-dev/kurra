SET statement_timeout = 0;

DELETE FROM registry_signing_keys WHERE key_type = 'notation';

ALTER TABLE registry_signing_keys
    DROP CONSTRAINT registry_signing_keys_key_type_check,
    ADD CONSTRAINT registry_signing_keys_key_type_check
        CHECK (key_type IN ('openpgp', 'rsa', 'cosign'));
