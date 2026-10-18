SET statement_timeout = 0;

DELETE FROM oci_signed_children WHERE kind = 'signature';

ALTER TABLE oci_signed_children
    DROP CONSTRAINT oci_signed_children_pkey,
    ADD PRIMARY KEY (registry_id, repo, child_digest);

ALTER TABLE oci_signed_children DROP COLUMN kind;
