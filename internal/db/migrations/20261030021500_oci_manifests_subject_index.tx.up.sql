SET statement_timeout = 0;

-- The referrers of a subject are found by the subject's digest, so a page of
-- them costs the referrers it walks, not every manifest of the repository.
CREATE INDEX IF NOT EXISTS idx_oci_manifests_subject
    ON oci_manifests (registry_id, subject_digest) WHERE subject_digest IS NOT NULL;
