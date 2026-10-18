SET statement_timeout = 0;

-- Cosign public keys (PEM, PKIX) join OpenPGP and RSA keys, to check the
-- key-based signatures of images on a Docker or Helm mirror. A cosign key's
-- fingerprint is the hex SHA-256 of its PKIX DER and its key_id the first 16
-- digits of that, as for an RSA key, so the existing fingerprint and key_id
-- checks already fit.
ALTER TABLE registry_signing_keys
    DROP CONSTRAINT registry_signing_keys_key_type_check,
    ADD CONSTRAINT registry_signing_keys_key_type_check
        CHECK (key_type IN ('openpgp', 'rsa', 'cosign'));
