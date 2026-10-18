SET statement_timeout = 0;

-- A signed index vouches for the manifests it lists in two ways: a keyless
-- cosign signature, which is the build attestation, and a signature made with a
-- registered key, which is the registry signature. A manifest can be vouched
-- for by both, so a child is noted once per kind.
ALTER TABLE oci_signed_children
    ADD COLUMN kind text NOT NULL DEFAULT 'attestation'
        CHECK (kind IN ('attestation', 'signature'));

ALTER TABLE oci_signed_children
    DROP CONSTRAINT oci_signed_children_pkey,
    ADD PRIMARY KEY (registry_id, repo, child_digest, kind);
