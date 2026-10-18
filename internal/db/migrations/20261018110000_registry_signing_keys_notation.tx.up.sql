SET statement_timeout = 0;

-- X.509 certificates join OpenPGP, RSA and cosign keys, to check the Notation
-- signatures of images on a Docker or Helm mirror: the certificates a
-- signature's chain must contain to be trusted. A certificate's fingerprint is
-- the hex SHA-256 of its DER and its key_id the first 16 digits of that, as for
-- an RSA or cosign key, so the existing fingerprint and key_id checks already
-- fit.
ALTER TABLE registry_signing_keys
    DROP CONSTRAINT registry_signing_keys_key_type_check,
    ADD CONSTRAINT registry_signing_keys_key_type_check
        CHECK (key_type IN ('openpgp', 'rsa', 'cosign', 'notation'));
