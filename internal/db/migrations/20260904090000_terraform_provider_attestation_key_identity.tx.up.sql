SET statement_timeout = 0;

-- The signing key's public identity (name, email, key id, created,
-- expires) alongside its already-recorded fingerprint — see
-- internal/registry/terraform.SigningKeyInfo's doc for where this comes
-- from (the verified openpgp.Entity itself, at Adapter.Fetch time) and
-- internal/api/terraform_attestation.go for how it reaches the package
-- detail page. Nullable: a row recorded before this migration only ever
-- populated key_fingerprint.
ALTER TABLE terraform_provider_attestations
    ADD COLUMN key_id text,
    ADD COLUMN key_name text,
    ADD COLUMN key_email text,
    ADD COLUMN key_created_at timestamptz,
    ADD COLUMN key_expires_at timestamptz;
