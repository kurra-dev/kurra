SET statement_timeout = 0;

ALTER TABLE cached_artifacts
    DROP COLUMN sig_provenance,
    DROP COLUMN att_provenance;
