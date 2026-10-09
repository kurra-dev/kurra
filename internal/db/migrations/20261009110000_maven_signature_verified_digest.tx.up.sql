SET statement_timeout = 0;

-- The content digest a signature's sig_state was judged against. A valid or
-- invalid state counts only while it equals the digest of the file the
-- signature covers; replacing that file leaves a stale judgement behind, and
-- the signature is verified again before its version is served.
ALTER TABLE maven_package_files ADD COLUMN sig_verified_digest text NOT NULL DEFAULT '';
