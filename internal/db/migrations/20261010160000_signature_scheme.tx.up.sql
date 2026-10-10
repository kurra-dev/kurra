SET statement_timeout = 0;

-- What a kept verification compared: a signature over metadata, or a hash
-- against a checksum log. Empty on records kept before this column, which
-- were all signatures.
ALTER TABLE cached_artifacts ADD COLUMN sig_scheme text NOT NULL DEFAULT '';
