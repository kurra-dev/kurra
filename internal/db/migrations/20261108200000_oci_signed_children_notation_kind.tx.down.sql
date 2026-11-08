SET statement_timeout = 0;

DELETE FROM oci_signed_children WHERE kind = 'notation';

ALTER TABLE oci_signed_children
    DROP CONSTRAINT oci_signed_children_kind_check,
    ADD CONSTRAINT oci_signed_children_kind_check
        CHECK (kind IN ('attestation', 'signature'));
