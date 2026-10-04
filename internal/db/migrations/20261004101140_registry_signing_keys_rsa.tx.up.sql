SET statement_timeout = 0;

-- RSA public keys (PEM, PKIX) join OpenPGP keys. An RSA key's fingerprint is
-- the hex SHA-256 of its PKIX DER and its key_id the first 16 digits of that,
-- so the existing fingerprint and key_id checks already fit.
ALTER TABLE registry_signing_keys
    DROP CONSTRAINT registry_signing_keys_key_type_check,
    ADD CONSTRAINT registry_signing_keys_key_type_check
        CHECK (key_type IN ('openpgp', 'rsa'));
