SET statement_timeout = 0;

-- Where and how a verified attestation says a cached file was built (source
-- repository, commit, workflow, run), read from the signer's certificate. NULL
-- when the verification kept none. sig_provenance belongs to the record in
-- sig_*, att_provenance to the one in att_*.
ALTER TABLE cached_artifacts
    ADD COLUMN sig_provenance jsonb,
    ADD COLUMN att_provenance jsonb;
