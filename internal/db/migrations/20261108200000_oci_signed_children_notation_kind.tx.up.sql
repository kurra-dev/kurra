SET statement_timeout = 0;

-- A Notation signature over an index vouches for the manifests it lists too,
-- kept apart from the cosign kinds.
ALTER TABLE oci_signed_children
    DROP CONSTRAINT oci_signed_children_kind_check,
    ADD CONSTRAINT oci_signed_children_kind_check
        CHECK (kind IN ('attestation', 'signature', 'notation'));
